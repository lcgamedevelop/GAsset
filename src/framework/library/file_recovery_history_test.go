package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileRecoveryHistoryPagesAndRetainsRestoredReceipts(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "history", root)
	session.Generation = "open-first"
	files := NewFiles(state)
	firstName, secondName := "first.txt", "second.txt"
	for _, name := range []string{firstName, secondName} {
		writeUndoFixture(t, filepath.Join(root.Path, name), name)
	}
	first := deleteFixture(t, files, session, root, firstName, Delete)
	second := deleteFixture(t, files, session, root, secondName, Delete)
	page, err := files.RecoveryHistory(t.Context(), session, 1, "", false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Token != second.UndoToken ||
		page.Items[0].Path != secondName || page.Items[0].RootID != root.ID ||
		page.Items[0].DeletedAt == "" || page.Items[0].State != RecoveryAvailable || page.Cursor == "" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	next, err := files.RecoveryHistory(t.Context(), session, 1, page.Cursor, false)
	if err != nil || len(next.Items) != 1 || next.Items[0].Token != first.UndoToken || next.Cursor != "" {
		t.Fatalf("second page: %+v %v", next, err)
	}
	if _, err := files.RecoveryHistory(t.Context(), session, 1, page.Cursor, true); !errors.Is(err, ErrRecoveryHistoryChanged) {
		t.Fatalf("different filter accepted cursor: %v", err)
	}
	restored, err := files.Undo(t.Context(), session, second.UndoToken)
	if err != nil || !validOperationToken(restored.OperationID) {
		t.Fatal(err)
	}
	if _, err := files.RecoveryHistory(t.Context(), session, 1, page.Cursor, false); !errors.Is(err, ErrRecoveryHistoryChanged) {
		t.Fatalf("restored receipt did not invalidate cursor: %v", err)
	}
	// Completion remains in history after the workspace reopens and the
	// restored object is changed in place.
	writeUndoFixture(t, filepath.Join(root.Path, secondName), "later replacement content")
	session.cancel()
	reopened := recoverySession(t, "history", root)
	reopened.Generation = "open-second"
	files = NewFiles(state)
	page, err = files.RecoveryHistory(t.Context(), reopened, 0, "", false)
	if err != nil || len(page.Items) != 2 || page.Items[0].Token != second.UndoToken ||
		page.Items[0].State != RecoveryRestored || page.Items[0].RestoredAt == "" ||
		page.Items[0].InverseID != restored.OperationID {
		t.Fatalf("restored receipt after reopening: %+v %v", page, err)
	}
	page, err = files.RecoveryHistory(t.Context(), reopened, 0, "", true)
	if err != nil || len(page.Items) != 1 || page.Items[0].Token != first.UndoToken {
		t.Fatalf("available filter: %+v %v", page, err)
	}
	foreign := recoverySession(t, "other-history", root)
	page, err = files.RecoveryHistory(t.Context(), foreign, 0, "", false)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("foreign history: %+v %v", page, err)
	}
	if replay, err := files.Undo(t.Context(), reopened, second.UndoToken); err != nil || replay != restored {
		t.Fatalf("archived token lost its restore receipt: %+v %v", replay, err)
	}
}

func TestFileRecoveryHistoryRecognizesPublishedRestoreAfterInterruption(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "history-interrupted", root)
	files := NewFiles(state)
	name := "published.txt"
	writeUndoFixture(t, filepath.Join(root.Path, name), "recoverable")
	deletion := deleteFixture(t, files, session, root, name, Delete)
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	slot, _, err := openRecoveryDirectory(workspace, string(deletion.UndoToken))
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	record, err := readRecovery(slot, session, deletion.UndoToken)
	if err != nil {
		t.Fatal(err)
	}
	record.RestoreStarted = record.Created
	if err := writeRecoveryRecord(t.Context(), slot, record, true); err != nil {
		t.Fatal(err)
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	if err := moveUnoccupied(slot, recoveryAsset, mount, name); err != nil {
		t.Fatal(err)
	}
	reopened := recoverySession(t, "history-interrupted", root)
	files = NewFiles(state)
	page, err := files.RecoveryHistory(t.Context(), reopened, 0, "", false)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != RecoveryRestored || page.Items[0].RestoredAt != "" {
		t.Fatalf("interrupted receipt after publication: %+v %v", page, err)
	}
	path := filepath.Join(root.Path, name)
	receipt, err := files.Undo(t.Context(), reopened, deletion.UndoToken)
	if err != nil || receipt.Path != path {
		t.Fatalf("retry published restore: %+v %v", receipt, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	page, err = files.RecoveryHistory(t.Context(), reopened, 0, "", false)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != RecoveryRestored || page.Items[0].RestoredAt == "" {
		t.Fatalf("completed receipt disappeared when its target left: %+v %v", page, err)
	}
	if _, err := files.Undo(t.Context(), reopened, deletion.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("completed receipt accepted a second retry: %v", err)
	}
}
