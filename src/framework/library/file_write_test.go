package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestKeyedFileWriteReplaysKeepBothAfterUndo(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "write-key", root)
	name := "notes.txt"
	occupied := filepath.Join(root.Path, name)
	writeUndoFixture(t, occupied, "existing")
	request := FileRequest{Action: Write, Session: session, DestinationRoot: root, Name: name,
		Contents: []byte("\ufeff新文档\r\n"), RequestKey: "new-notes", KeepBoth: true}
	write := requireUndoReceipt(t, NewFiles(state), request)
	if write.Path == occupied || !validOperationToken(write.OperationID) {
		t.Fatalf("expected a durable separate write: %+v", write)
	}
	session.cancel()
	request.Session = recoverySession(t, "write-key", root)
	files := NewFiles(state)
	if replay := requireUndoReceipt(t, files, request); replay != write {
		t.Fatalf("retry created another receipt: %+v", replay)
	}
	conflict := request
	conflict.Contents = []byte("different")
	if _, err := files.Execute(t.Context(), conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("request key accepted a different body: %v", err)
	}
	conflict = request
	conflict.Name = "other.txt"
	if _, err := files.Execute(t.Context(), conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("request key accepted a different destination: %v", err)
	}
	protected := request
	protected.Name, protected.RequestKey = ".gasset-write-private", "protected"
	if _, err := files.Execute(t.Context(), protected); err == nil {
		t.Fatal("write accepted an application-owned path")
	}
	assertRecoveryBytes(t, occupied, "existing")
	assertRecoveryBytes(t, write.Path, string(request.Contents))
	if _, err := files.Undo(t.Context(), request.Session, write.UndoToken); err != nil {
		t.Fatal(err)
	}
	if replay := requireUndoReceipt(t, NewFiles(state), request); replay != write {
		t.Fatalf("retry after undo lost receipt: %+v", replay)
	}
	if _, err := os.Stat(write.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry recreated undone file: %v", err)
	}
	visible, err := os.ReadDir(root.Path)
	if err != nil || len(visible) != 1 || visible[0].Name() != name {
		t.Fatalf("retry left a duplicate or stage: %v %v", visible, err)
	}
}

func TestKeyedFileWriteResumesBeforeAndAfterPublication(t *testing.T) {
	for _, phase := range []string{"prepared", "placed"} {
		t.Run(phase, func(t *testing.T) {
			root, state := undoFixtureRoot(t), t.TempDir()
			session := recoverySession(t, "write-resume", root)
			files := NewFiles(state)
			request := FileRequest{Action: Write, Session: session, DestinationRoot: root, Name: "notes.txt",
				Contents: []byte("saved before stopping\n"), RequestKey: "first", KeepBoth: true}
			workspace, err := files.openRecovery(session, true)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			mount, err := openPhysicalMount(root)
			if err != nil {
				t.Fatal(err)
			}
			defer mount.Close()
			id := keyedOperationID("file-write-v1", session.Workspace.ID, request.RequestKey)
			record, err := prepareKeyedTextWrite(t.Context(), request, workspace, mount,
				request.Name, id, writeInputDigest(request, "."))
			if err != nil {
				t.Fatal(err)
			}
			if phase == "placed" {
				if err := moveUnoccupied(mount, record.WriteRequest.Stage, mount, request.Name); err != nil {
					t.Fatal(err)
				}
			}
			session.cancel()
			request.Session = recoverySession(t, "write-resume", root)
			files = NewFiles(state)
			page, err := files.OperationReceipt(t.Context(), request.Session, id, false)
			if err != nil || len(page.Items) != 0 {
				t.Fatalf("pending write appeared in history: %+v, %v", page, err)
			}
			if _, err := files.Undo(t.Context(), request.Session, id); !errors.Is(err, ErrUndoUnavailable) {
				t.Fatalf("pending write was reversible: %v", err)
			}
			target := filepath.Join(root.Path, request.Name)
			if phase == "prepared" {
				closedJournal, err := files.openRecovery(request.Session, false)
				if err != nil {
					t.Fatal(err)
				}
				if err := closedJournal.Close(); err != nil {
					t.Fatal(err)
				}
				partial, err := files.resumeTextWrite(t.Context(), request.Session, closedJournal,
					record, writeInputDigest(request, "."), nil)
				if err == nil || partial.Path != "" {
					t.Fatalf("retry ignored a failed journal sync: %+v, %v", partial, err)
				}
				if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("retry published before syncing the journal: %v", err)
				}
				assertRecoveryBytes(t, filepath.Join(root.Path, record.WriteRequest.Stage), string(request.Contents))

				writeUndoFixture(t, target, "unrelated occupant")
				if _, err := files.Execute(t.Context(), request); !errors.Is(err, ErrConflict) {
					t.Fatalf("retry bypassed its reserved name: %v", err)
				}
				assertRecoveryBytes(t, target, "unrelated occupant")
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
			}
			write := requireUndoReceipt(t, files, request)
			if write.Path != target || write.OperationID != id || write.UndoToken != id {
				t.Fatalf("retry discarded its reservation: %+v", write)
			}
			assertRecoveryBytes(t, target, string(request.Contents))
			if _, err := mount.Lstat(record.WriteRequest.Stage); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("retry left the staged file: %v", err)
			}
		})
	}
}

func TestValidatedFileWriteChecksAdmissionAndReplays(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "validated-write", root)
	files := NewFiles(state)
	request := FileRequest{Action: Write, Session: session, DestinationRoot: root, Name: "diagram.mmd",
		Contents: []byte("\ufeffclassDiagram\r\nclass Asset"), RequestKey: "new-diagram"}
	ctx := t.Context()
	allow := func() error { return nil }
	withdrawn := errors.New("authorization withdrawn")
	invalid := errors.New("invalid document")
	const purpose = "diagram-create-v1:class"
	if _, err := files.WriteValidatedText(ctx, request, purpose, allow, func(context.Context) error {
		return invalid
	}); !errors.Is(err, invalid) {
		t.Fatalf("validation: %v", err)
	}
	target := filepath.Join(root.Path, request.Name)
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation created a file: %v", err)
	}
	checks, validations := 0, 0
	receipt, err := files.WriteValidatedText(ctx, request, purpose, func() error {
		checks++
		if checks == 3 {
			return withdrawn
		}
		return nil
	}, func(ctx context.Context) error {
		validations++
		return files.WithSourceWrite(ctx, allow)
	})
	if !errors.Is(err, withdrawn) || checks != 3 || validations != 1 || receipt.OperationID != "" {
		t.Fatalf("write published after revocation: %+v, checks=%d validations=%d %v", receipt, checks, validations, err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("revocation created a file: %v", err)
	}

	session.cancel()
	request.Session = recoverySession(t, "validated-write", root)
	files = NewFiles(state)
	offline := func(context.Context) error { return errors.New("the renderer is offline") }
	writeUndoFixture(t, target, "existing file")
	if _, err := files.WriteValidatedText(ctx, request, purpose, allow, offline); !errors.Is(err, ErrConflict) {
		t.Fatalf("pending validated write replaced an existing file: %v", err)
	}
	assertRecoveryBytes(t, target, "existing file")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	receipt, err = files.WriteValidatedText(ctx, request, purpose, allow, offline)
	if err != nil || receipt.Path != target || !validOperationToken(receipt.OperationID) || receipt.UndoToken != receipt.OperationID {
		t.Fatalf("resume without validation: %+v %v", receipt, err)
	}
	assertRecoveryBytes(t, target, string(request.Contents))
	if _, err := files.Execute(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("generic write replayed another purpose: %v", err)
	}
	if _, err := files.WriteValidatedText(ctx, request, "diagram-create-v1:mindmap", allow, offline); !errors.Is(err, ErrConflict) {
		t.Fatalf("other diagram kind replayed the write: %v", err)
	}
	if _, err := files.Undo(ctx, request.Session, receipt.UndoToken); err != nil {
		t.Fatal(err)
	}
	if replay, err := files.WriteValidatedText(ctx, request, purpose, allow, offline); replay != receipt || err != nil {
		t.Fatalf("retry after undo changed receipt: %+v %v", replay, err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry recreated undone file: %v", err)
	}
}

func TestValidatedFileWriteCreatesOnlyRequiredAncestors(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "validated-write-folders", root)
	files := NewFiles(state)
	request := FileRequest{Action: Write, Session: session, DestinationRoot: root, Directory: "New/Nested",
		Name: "diagram.mmd", Contents: []byte("classDiagram\nclass Asset"), RequestKey: "new-diagram"}
	allow := func() error { return nil }
	invalid := errors.New("invalid document")
	ctx := t.Context()
	const purpose = "diagram-create-v1:class"
	if _, err := files.WriteValidatedText(ctx, request, purpose, allow, func(context.Context) error {
		return invalid
	}); !errors.Is(err, invalid) {
		t.Fatalf("validation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root.Path, "New")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation created a destination folder: %v", err)
	}
	validate := func(context.Context) error { return nil }
	receipt, err := files.WriteValidatedText(ctx, request, purpose, allow, validate)
	if err != nil || receipt.OperationID == "" {
		t.Fatalf("create inside new nested folder: %+v %v", receipt, err)
	}
	assertRecoveryBytes(t, receipt.Path, string(request.Contents))
	if _, err := files.Undo(ctx, session, receipt.UndoToken); err != nil {
		t.Fatal(err)
	}
	ancestors := filepath.Join(root.Path, filepath.FromSlash(request.Directory))
	if items, err := os.ReadDir(ancestors); err != nil || len(items) != 0 {
		t.Fatalf("undo did not preserve the now-empty destination: %v %v", items, err)
	}
	link := filepath.Join(root.Path, "Link")
	if err := os.Symlink(ancestors, link); err != nil {
		t.Logf("optional symbolic link fixture is unavailable: %v", err)
		return
	}
	request.Directory, request.RequestKey = "Link/Unexpected", "link-diagram"
	if _, err := files.WriteValidatedText(ctx, request, purpose, allow, validate); err == nil {
		t.Fatal("source creation followed a symbolic link")
	}
	if items, err := os.ReadDir(ancestors); err != nil || len(items) != 0 {
		t.Fatalf("source creation changed the directory behind the link: %v %v", items, err)
	}
}
