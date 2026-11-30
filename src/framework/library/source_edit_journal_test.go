package library

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	editRelative = "note.txt"
	editBefore   = "first text"
	editAfter    = "saved workspace text"
)

type sourceEditFixture struct {
	root    Root
	session *Session
	files   *Files
	path    string
	initial SourceSnapshot
}

func newSourceEditFixture(t *testing.T) sourceEditFixture {
	t.Helper()
	root := undoFixtureRoot(t)
	path := filepath.Join(root.Path, editRelative)
	writeUndoFixture(t, path, editBefore)
	initial, err := root.ReadSourceSnapshot(t.Context(), editRelative, maxReplaceUndoBytes)
	if err != nil {
		t.Fatal(err)
	}
	return sourceEditFixture{root: root, session: recoverySession(t, "workspace-edit", root),
		files: NewFiles(t.TempDir()), path: path, initial: initial}
}

func (fixture sourceEditFixture) restart(t *testing.T) sourceEditFixture {
	t.Helper()
	fixture.session.cancel()
	fixture.session = recoverySession(t, "workspace-edit", fixture.root)
	fixture.files = NewFiles(fixture.files.recoveryStateDir)
	return fixture
}

func (fixture sourceEditFixture) save(t *testing.T, revision, body, requestKey string) SourceSnapshot {
	t.Helper()
	snapshot, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root,
		editRelative, revision, []byte(body), maxReplaceUndoBytes, requestKey)
	if err != nil || snapshot.Receipt == nil || snapshot.Receipt.Action != Replace ||
		snapshot.Receipt.OperationID == "" || snapshot.Receipt.UndoToken != snapshot.Receipt.OperationID ||
		snapshot.Receipt.Path != fixture.path || string(snapshot.Body) != body {
		t.Fatalf("workspace save did not return its durable receipt: %+v %v", snapshot.Receipt, err)
	}
	return snapshot
}

func TestWorkspaceSourceEditPersistsAndReplays(t *testing.T) {
	fixture := newSourceEditFixture(t)
	first := fixture.save(t, fixture.initial.Revision, editAfter, "first")
	live, err := fixture.root.ReadSourceSnapshot(t.Context(), editRelative, maxReplaceUndoBytes)
	if err != nil || live.Revision != first.Revision {
		t.Fatalf("saved revision does not match the live file: %v", err)
	}
	second := fixture.save(t, first.Revision, "a distinct second edit", "second")
	if first.Receipt.OperationID == second.Receipt.OperationID {
		t.Fatal("new edit reused an unrelated operation ID")
	}
	fixture = fixture.restart(t)
	for _, changed := range []struct {
		relative string
		revision string
		body     string
	}{
		{editRelative, first.Revision, editAfter},
		{editRelative, fixture.initial.Revision, "different requested text"},
		{"other.txt", fixture.initial.Revision, editAfter},
	} {
		if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root,
			changed.relative, changed.revision, []byte(changed.body), maxReplaceUndoBytes, "first"); !errors.Is(err, ErrConflict) {
			t.Fatalf("request key accepted different input: %v", err)
		}
	}
	if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
		fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, "new key"); !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("unrelated request replayed stale text: %v", err)
	}
	replayed := fixture.save(t, fixture.initial.Revision, editAfter, "first")
	if *replayed.Receipt != *first.Receipt || replayed.Revision != first.Revision {
		t.Fatal("replay did not return the original save")
	}
	assertRecoveryBytes(t, fixture.path, "a distinct second edit")
	undo, err := fixture.files.Undo(t.Context(), fixture.session, second.Receipt.UndoToken)
	if err != nil || undo.UndoToken == "" {
		t.Fatalf("undo current source edit: %+v %v", undo, err)
	}
	assertRecoveryBytes(t, fixture.path, editAfter)
	fixture.save(t, first.Revision, "a distinct second edit", "second")
	assertRecoveryBytes(t, fixture.path, editAfter)
	page, err := fixture.files.OperationHistory(t.Context(), fixture.session, 0, "", false)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("unexpected history: %+v %v", page, err)
	}
	encoded, err := json.Marshal(page)
	if err != nil || strings.Contains(string(encoded), editAfter) || strings.Contains(string(encoded), editBefore) ||
		strings.Contains(string(encoded), "a distinct second edit") {
		t.Fatalf("history leaked source text: %v", err)
	}
}

func TestTransformedSourceEditRechecksAuthorizationBeforePublication(t *testing.T) {
	fixture := newSourceEditFixture(t)
	catalog, err := OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	fixture.session.Catalog = catalog
	if err := catalog.Scan(t.Context(), fixture.root, ".", nil); err != nil {
		t.Fatal(err)
	}
	items, err := catalog.List(t.Context(), Query{RootID: fixture.root.ID, Directory: "."})
	if err != nil || len(items) != 1 {
		t.Fatalf("index source fixture: %+v %v", items, err)
	}
	fingerprint := sha256.Sum256([]byte(editAfter))
	const key = "editor request"
	withdrawn := errors.New("authorization withdrawn")
	var checks, transforms int
	transform := func(_ Root, _ string, before []byte) ([]byte, error) {
		transforms++
		if string(before) != editBefore {
			t.Fatalf("unexpected transformation input: %q", before)
		}
		// Calling another admitted operation here verifies that the expensive
		// transformation does not run under the shared file-write lock.
		err := fixture.files.WithSourceWrite(t.Context(), func() error { return nil })
		return []byte(editAfter), err
	}
	_, err = fixture.files.TransformIndexedWorkspaceSource(t.Context(), fixture.session, items[0].ID,
		fixture.initial.Revision, fingerprint, maxReplaceUndoBytes, key, func() error {
			checks++
			if checks > 1 {
				return withdrawn
			}
			return nil
		}, transform)
	if !errors.Is(err, withdrawn) || checks != 2 || transforms != 1 {
		t.Fatalf("edit should stop before publication: checks=%d transforms=%d, %v", checks, transforms, err)
	}
	assertRecoveryBytes(t, fixture.path, editBefore)
	fixture = fixture.restart(t)
	fixture.session.Catalog = catalog
	resumed, err := fixture.files.TransformIndexedWorkspaceSource(t.Context(), fixture.session, items[0].ID,
		fixture.initial.Revision, fingerprint, maxReplaceUndoBytes, key, func() error { return nil }, transform)
	if err != nil || transforms != 1 || resumed.Receipt == nil || resumed.Body != nil || resumed.Revision == "" {
		t.Fatalf("durable stage did not resume without a second transform: %+v %v", resumed, err)
	}
	assertRecoveryBytes(t, fixture.path, editAfter)
}

func TestWorkspaceSourceEditResumesAtPublicationBoundaries(t *testing.T) {
	for _, step := range []string{"prepared", "retired", "published", "committed"} {
		t.Run(step, func(t *testing.T) {
			fixture := newSourceEditFixture(t)
			workspace, err := fixture.files.openRecovery(fixture.session, true)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			id := sourceEditID(fixture.session, "first")
			record, err := fixture.files.prepareWorkspaceEditTarget(t.Context(), fixture.session, workspace,
				sourceEditTarget{root: fixture.root, relative: editRelative}, fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, "first", id)
			if err != nil {
				t.Fatal(err)
			}
			output, name, err := record.Output.open()
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			stage, err := openRecoveryStage(output, record.Edit.Stage, record.Edit.StageIdentity)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			if step != "prepared" {
				if err := moveUnoccupied(output, name, stage, replaceBackup); err != nil {
					t.Fatal(err)
				}
			}
			if step == "published" || step == "committed" {
				if err := moveUnoccupied(stage, replaceCandidate, output, name); err != nil {
					t.Fatal(err)
				}
			}
			expected := editAfter
			if step == "committed" {
				record.Published = true
				if err := writeOperationRecord(t.Context(), workspace, record, true); err != nil {
					t.Fatal(err)
				}
				expected = "new text after commit"
				writeUndoFixture(t, fixture.path, expected)
			} else {
				history, err := fixture.files.OperationReceipt(t.Context(), fixture.session, id, false)
				if err != nil || len(history.Items) != 0 {
					t.Fatalf("uncommitted workspace edit visible in history: %+v %v", history, err)
				}
				if _, err := fixture.files.Undo(t.Context(), fixture.session, id); !errors.Is(err, ErrUndoUnavailable) {
					t.Fatalf("uncommitted workspace edit could be undone: %v", err)
				}
			}
			fixture = fixture.restart(t)
			if step == "retired" {
				writeUndoFixture(t, fixture.path, "unrelated occupant")
				if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
					fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, "first"); !errors.Is(err, ErrConflict) {
					t.Fatalf("retry accepted occupied path: %v", err)
				}
				assertRecoveryBytes(t, fixture.path, "unrelated occupant")
				assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceBackup), editBefore)
				if err := os.Remove(fixture.path); err != nil {
					t.Fatal(err)
				}
			}
			continued := fixture.save(t, fixture.initial.Revision, editAfter, "first")
			if continued.Receipt.OperationID != id || continued.Revision != record.Edit.AfterRevision {
				t.Fatal("retry replaced the saved identity or revision")
			}
			assertRecoveryBytes(t, fixture.path, expected)
			if _, err := output.Lstat(record.Edit.Stage); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("completed save retained an owned stage: %v", err)
			}
		})
	}
}

func TestWorkspaceSourceEditRejectsStaleAndAllowsUnkeyedReplace(t *testing.T) {
	fixture := newSourceEditFixture(t)
	unkeyed, err := fixture.files.ReplaceSource(t.Context(), fixture.root, editRelative, fixture.initial.Revision,
		[]byte{0xff, 0x00}, maxReplaceUndoBytes)
	if err != nil || unkeyed.Receipt != nil {
		t.Fatalf("unexpected receipt for unkeyed replacement: %+v %v", unkeyed.Receipt, err)
	}
	writeUndoFixture(t, fixture.path, "some external change")
	if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
		fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, "first"); !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("workspace save accepted a stale input: %v", err)
	}
	if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, undoFixtureRoot(t), editRelative,
		fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, "first"); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("workspace save accepted an ungranted root: %v", err)
	}
	if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
		fixture.initial.Revision, []byte(editAfter), len(editAfter)-1, "first"); err == nil {
		t.Fatal("workspace save accepted bytes beyond the requested limit")
	}
	for _, key := range []string{"", strings.Repeat("x", 129)} {
		if _, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
			fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, key); err == nil {
			t.Fatal("workspace save accepted an invalid request key")
		}
	}
	assertRecoveryBytes(t, fixture.path, "some external change")
}

func TestWorkspaceSourceEditReturnsReceiptWhenCommitFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an enforced Unix workspace write denial")
	}
	fixture := newSourceEditFixture(t)
	workspace, err := fixture.files.openRecovery(fixture.session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	const key = "commit interruption"
	id := sourceEditID(fixture.session, key)
	record, err := fixture.files.prepareWorkspaceEditTarget(t.Context(), fixture.session, workspace,
		sourceEditTarget{root: fixture.root, relative: editRelative}, fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, key, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(workspace.Name(), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(workspace.Name(), 0o700)
	partial, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root,
		editRelative, fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, key)
	if !errors.Is(err, fs.ErrPermission) || partial.Receipt == nil || partial.Receipt.OperationID != id {
		t.Fatalf("published save lost the receipt after commit failure: %+v %v", partial.Receipt, err)
	}
	assertRecoveryBytes(t, fixture.path, editAfter)
	assertRecoveryBytes(t, filepath.Join(fixture.root.Path, record.Edit.Stage, replaceBackup), editBefore)
	if err := os.Chmod(workspace.Name(), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture = fixture.restart(t)
	retried := fixture.save(t, fixture.initial.Revision, editAfter, key)
	if *retried.Receipt != *partial.Receipt || retried.Revision != partial.Revision {
		t.Fatal("partial save did not finalize the same receipt")
	}
	if _, err := os.Lstat(filepath.Join(fixture.root.Path, record.Edit.Stage)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("completed trial left its private backup: %v", err)
	}
}
