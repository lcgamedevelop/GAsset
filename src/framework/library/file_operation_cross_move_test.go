package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCrossVolumeMoveNormalEntriesAndUndo(t *testing.T) {
	for _, clipboard := range []bool{false, true} {
		mode := "indexed"
		if clipboard {
			mode = "clipboard"
		}
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			source := undoFixtureRoot(t)
			destination := crossVolumeTestRoot(t, state)
			newSession := func() *Session {
				session := recoverySession(t, "volume-move", source)
				session.Workspace.Roots = append(session.Workspace.Roots, destination)
				return session
			}
			session := newSession()
			files := NewFiles(state)
			const name = "Asset folder"
			path := filepath.Join(source.Path, name)
			if err := os.MkdirAll(filepath.Join(path, "Empty"), 0o750); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(path, "original.bin")
			writeUndoFixture(t, file, "binary\x00\xff")
			stamp := time.Unix(1761000000, 123456000)
			if err := os.Chtimes(file, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			var moved Receipt
			if clipboard {
				selection, err := CaptureImportSource(path)
				if err != nil {
					t.Fatal(err)
				}
				selection.session, selection.root, selection.relative = session, source, name
				target, err := session.CaptureImportTarget(t.Context(), ViewState{RootID: destination.ID}, Entry{})
				if err != nil {
					t.Fatal(err)
				}
				moved, err = files.PasteSelection(t.Context(), selection, target, Move, false)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				moved = requireUndoReceipt(t, files, FileRequest{
					Action: Move, Session: session, SourceRoot: source,
					Source: undoFixtureEntry(t, source, name), DestinationRoot: destination,
				})
			}
			if moved.OperationID == "" || moved.OperationID != moved.UndoToken ||
				moved.Path != filepath.Join(destination.Path, name) || moved.PublicationPending || moved.CleanupPending {
				t.Fatalf("cross-volume move did not finish: %+v", moved)
			}
			check := func(root string) {
				t.Helper()
				member := filepath.Join(root, "original.bin")
				assertRecoveryBytes(t, member, "binary\x00\xff")
				info, err := os.Stat(member)
				if err != nil || info.Mode().Perm() != original.Mode().Perm() || !info.ModTime().Equal(original.ModTime()) {
					t.Fatalf("cross-volume metadata changed: %v, %v", info, err)
				}
				children, err := os.ReadDir(filepath.Join(root, "Empty"))
				if err != nil || len(children) != 0 {
					t.Fatalf("missing empty directory: %v, %v", children, err)
				}
			}
			check(moved.Path)
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("old source remains after move: %v", err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			session.cancel()
			session = newSession()
			files = NewFiles(state)
			if _, err := files.Undo(t.Context(), session, moved.UndoToken); !errors.Is(err, ErrConflict) {
				t.Fatalf("inverse ignored a later source-path occupant: %v", err)
			}
			check(moved.Path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			inverse, err := files.Undo(t.Context(), session, moved.UndoToken)
			if err != nil || inverse.Path != path || inverse.UndoToken == "" || inverse.Action != Undo ||
				inverse.PublicationPending || inverse.CleanupPending {
				t.Fatalf("failed to reverse cross-volume move: %+v, %v", inverse, err)
			}
			check(path)
			session.cancel()
			session = newSession()
			files = NewFiles(state)
			if replay, err := files.Undo(t.Context(), session, moved.UndoToken); err != nil || replay != inverse {
				t.Fatalf("inverse replay changed its receipt: %+v, %v", replay, err)
			}
			page, err := files.OperationReceipt(t.Context(), session, moved.OperationID, false)
			if err != nil || len(page.Items) != 1 || page.Items[0].InverseID != inverse.OperationID || !page.Items[0].Undone {
				t.Fatalf("forward receipt lost its inverse: %+v, %v", page, err)
			}
			if !clipboard {
				checkCrossMoveParentGuard(t, files, session, moved, inverse)
			}
			redo, err := files.Undo(t.Context(), session, inverse.UndoToken)
			if err != nil || redo.Path != moved.Path || redo.OperationID == inverse.OperationID {
				t.Fatalf("failed to reverse the inverse: %+v, %v", redo, err)
			}
			check(redo.Path)
		})
	}
}

func checkCrossMoveParentGuard(t *testing.T, files *Files, session *Session, moved, inverse Receipt) {
	t.Helper()
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	parent, err := readOperationRecord(workspace, session, moved.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	parent.Undone++
	if err := writeOperationRecord(t.Context(), workspace, parent, true); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Undo(t.Context(), session, inverse.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("direct undo accepted an inconsistent parent: %v", err)
	}
	if _, err := files.Retry(t.Context(), session, inverse.OperationID); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("retry accepted an inconsistent parent: %v", err)
	}
	if page, err := files.OperationReceipt(t.Context(), session, inverse.OperationID, false); err != nil || len(page.Items) != 0 {
		t.Fatalf("history exposed an inconsistent inverse: %+v, %v", page, err)
	}
	// Model a stopped process after publishing the inverse and before its parent marker.
	parent.Undone = 0
	if err := writeOperationRecord(t.Context(), workspace, parent, true); err != nil {
		t.Fatal(err)
	}
}

func TestCrossVolumeMoveRetryUsesReservedDestination(t *testing.T) {
	state := t.TempDir()
	source, target := undoFixtureRoot(t), crossVolumeTestRoot(t, state)
	newSession := func() *Session {
		session := recoverySession(t, "move-retry", source)
		session.Workspace.Roots = append(session.Workspace.Roots, target)
		return session
	}
	session, files := newSession(), NewFiles(state)
	const name = "Asset.txt"
	input := filepath.Join(source.Path, name)
	output := filepath.Join(target.Path, name)
	writeUndoFixture(t, input, "snapshot")
	mount, err := openPhysicalMount(source)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	targetMount, err := openPhysicalMount(target)
	if err != nil {
		t.Fatal(err)
	}
	defer targetMount.Close()
	origin, items := watchUndo(t.Context(), source, mount, name)
	dest, err := captureUndoLocation(target, targetMount, name)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := files.prepareOperation(t.Context(), undoRecord{
		session: session, action: Move, output: dest, source: origin, items: items,
	}, mount, name)
	if err != nil || draft.ID == "" {
		t.Fatalf("move could not reserve its document: %+v, %v", draft, err)
	}
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := draft.prepareCrossVolumeMove(t.Context(), workspace, true); err != nil {
		workspace.Close()
		t.Fatal(err)
	}
	workspace.Close()
	writeUndoFixture(t, output, "later occupant")
	session.cancel()
	session, files = newSession(), NewFiles(state)
	page, err := files.OperationReceipt(t.Context(), session, draft.ID, false)
	if err != nil || len(page.Items) != 1 || !page.Items[0].PublicationPending || page.Items[0].UndoToken != "" {
		t.Fatalf("pending forward move has no replayable history: %+v, %v", page, err)
	}
	foreign := recoverySession(t, "another-workspace", target)
	if _, err := files.Retry(t.Context(), foreign, draft.ID); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("foreign grant can retry move: %v", err)
	}
	if _, err := files.Undo(t.Context(), session, draft.ID); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("pending forward move could be undone: %v", err)
	}
	if result, err := files.Retry(t.Context(), session, draft.ID); !errors.Is(err, ErrConflict) ||
		result.OperationID != draft.ID || !result.PublicationPending || result.Path != "" {
		t.Fatalf("retry bypassed its reserved destination: %+v, %v", result, err)
	}
	assertRecoveryBytes(t, input, "snapshot")
	assertRecoveryBytes(t, output, "later occupant")
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	moved, err := files.Retry(t.Context(), session, draft.ID)
	if err != nil || moved.OperationID != draft.ID || moved.UndoToken != draft.ID ||
		moved.PublicationPending || moved.CleanupPending || moved.Path != output {
		t.Fatalf("retry did not publish its exact reservation: %+v, %v", moved, err)
	}
	assertRecoveryBytes(t, output, "snapshot")
	if _, err := os.Lstat(input); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed retry left source: %v", err)
	}
	if replay, err := files.Retry(t.Context(), session, draft.ID); err != nil || replay != moved {
		t.Fatalf("completed retry was not stable: %+v, %v", replay, err)
	}
}
