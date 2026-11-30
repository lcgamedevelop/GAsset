package library

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"testing"
)

func TestFileOperationHistoryOffersPendingInverseRetry(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "linked-history", root)
	files := NewFiles(state)
	forward := requireUndoReceipt(t, files, FileRequest{Action: NewFolder, Session: session, DestinationRoot: root, Name: "Created"})
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	record, err := readOperationRecord(workspace, session, forward.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	record.InverseID = UndoToken(recoveryPrefix + rand.Text())
	if err := record.beginUndo(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	workspace.Close()
	fixture := retentionFixture{files: files, session: session, root: root, location: record.Output, proof: record.Result,
		operationID: record.ID, token: record.InverseID}
	slot, parent, name, _ := fixture.start(t)
	if err := moveUnoccupied(parent, name, slot, recoveryAsset); err != nil {
		t.Fatal(err)
	}
	session.cancel()
	session = recoverySession(t, "linked-history", root)
	files = NewFiles(state)
	page, err := files.OperationHistory(t.Context(), session, 0, "", true)
	if err != nil || len(page.Items) != 1 || page.Items[0].UndoToken != forward.OperationID ||
		!page.Items[0].UndoPending || page.Items[0].InverseID != "" || page.Items[0].Undone {
		t.Fatalf("pending history should offer the forward retry only: %+v %v", page, err)
	}
	if undo, err := files.Undo(t.Context(), session, page.Items[0].UndoToken); err != nil || undo.OperationID != record.InverseID {
		t.Fatalf("history retry did not commit its reserved receipt: %+v %v", undo, err)
	}
	page, err = files.OperationHistory(t.Context(), session, 0, "", true)
	if err != nil || len(page.Items) != 1 || page.Items[0].UndoToken != record.InverseID || page.Items[0].UndoPending {
		t.Fatalf("successful retry should expose only the retained inverse: %+v %v", page, err)
	}
}

func TestFileOperationHistoryPagesBothJournals(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "file-history", root)
	session.Generation = "first"
	files := NewFiles(state)

	name := "deleted.txt"
	writeUndoFixture(t, filepath.Join(root.Path, name), "retained")
	deletion := deleteFixture(t, files, session, root, name, Trash)
	folder := requireUndoReceipt(t, files, FileRequest{Action: NewFolder, Session: session, DestinationRoot: root, Name: "Created"})

	page, err := files.OperationHistory(t.Context(), session, 1, "", false)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != folder.UndoToken ||
		page.Items[0].UndoToken != folder.UndoToken || page.Items[0].Action != NewFolder ||
		page.Items[0].RootID != root.ID || page.Items[0].Path != "Created" || page.Cursor == "" {
		t.Fatalf("first operation page: %+v, %v", page, err)
	}
	next, err := files.OperationHistory(t.Context(), session, 1, page.Cursor, false)
	if err != nil || len(next.Items) != 1 || next.Items[0].ID != deletion.UndoToken ||
		next.Items[0].Path != name || next.Items[0].Action != Trash || next.Cursor != "" {
		t.Fatalf("second operation page: %+v, %v", next, err)
	}
	if _, err := files.RecoveryHistory(t.Context(), session, 1, page.Cursor, false); !errors.Is(err, ErrRecoveryHistoryChanged) {
		t.Fatalf("recovery list accepted an operation cursor: %v", err)
	}
	if _, err := files.OperationHistory(t.Context(), session, 1, page.Cursor, true); !errors.Is(err, ErrOperationHistoryChanged) {
		t.Fatalf("different filter accepted an operation cursor: %v", err)
	}
	inverse, err := files.Undo(t.Context(), session, folder.UndoToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.OperationHistory(t.Context(), session, 1, page.Cursor, false); !errors.Is(err, ErrOperationHistoryChanged) {
		t.Fatalf("undo did not invalidate mixed history cursor: %v", err)
	}
	session.cancel()
	reopened := recoverySession(t, "file-history", root)
	reopened.Generation = "second"
	files = NewFiles(state)
	page, err = files.OperationHistory(t.Context(), reopened, 0, "", false)
	if err != nil || len(page.Items) != 3 || page.Items[0].ID != inverse.OperationID || page.Items[0].UndoOf != folder.OperationID ||
		page.Items[1].ID != folder.UndoToken || page.Items[1].InverseID != inverse.OperationID ||
		!page.Items[1].Undone || page.Items[1].UndoneAt == "" || page.Items[1].UndoToken != "" {
		t.Fatalf("history after reopening: %+v, %v", page, err)
	}
	page, err = files.OperationHistory(t.Context(), reopened, 0, "", true)
	if err != nil || len(page.Items) != 2 || page.Items[0].UndoToken != inverse.UndoToken || page.Items[1].UndoToken != deletion.UndoToken {
		t.Fatalf("available filter: %+v, %v", page, err)
	}
	exact, err := files.OperationReceipt(t.Context(), reopened, inverse.OperationID, false)
	if err != nil || len(exact.Items) != 1 || exact.Items[0].ID != inverse.OperationID ||
		exact.Items[0].UndoOf != folder.OperationID || exact.Cursor != "" {
		t.Fatalf("exact inverse lookup: %+v, %v", exact, err)
	}
	foreign := recoverySession(t, "foreign-file-history", root)
	page, err = files.OperationHistory(t.Context(), foreign, 0, "", false)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("foreign operation history: %+v, %v", page, err)
	}
	exact, err = files.OperationReceipt(t.Context(), foreign, inverse.OperationID, false)
	if err != nil || len(exact.Items) != 0 {
		t.Fatalf("foreign inverse lookup: %+v, %v", exact, err)
	}
}
