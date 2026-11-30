package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDurableFileOperationsReopenAndUndo(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "operations", root)
	files := NewFiles(state)
	source := filepath.Join(root.Path, "file.txt")
	writeUndoFixture(t, source, "original contents")
	create := func(request FileRequest) Receipt {
		t.Helper()
		request.Session = session
		receipt := requireUndoReceipt(t, files, request)
		if !validOperationToken(receipt.UndoToken) {
			t.Fatalf("missing durable receipt: %+v", receipt)
		}
		return receipt
	}
	newFolder := create(FileRequest{Action: NewFolder, DestinationRoot: root, Name: "Destination"})
	copyReceipt := create(FileRequest{Action: Copy, SourceRoot: root, DestinationRoot: root,
		Source: undoFixtureEntry(t, root, "file.txt"), Directory: "Destination"})
	rename := create(FileRequest{Action: Rename, SourceRoot: root, Source: undoFixtureEntry(t, root, "file.txt"),
		Name: "renamed.txt"})
	move := create(FileRequest{Action: Move, SourceRoot: root, DestinationRoot: root,
		Source: undoFixtureEntry(t, root, "renamed.txt"), Directory: "Destination"})
	session.cancel()

	session = recoverySession(t, "operations", root)
	other := recoverySession(t, "foreign-operations", root)
	files = NewFiles(state)
	if _, err := files.Undo(t.Context(), other, move.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("foreign workspace can use operation token: %v", err)
	}
	renamed := filepath.Join(root.Path, "renamed.txt")
	writeUndoFixture(t, renamed, "protected replacement")
	if _, err := files.Undo(t.Context(), session, move.UndoToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("occupied previous path: %v", err)
	}
	assertRecoveryBytes(t, renamed, "protected replacement")
	assertRecoveryBytes(t, move.Path, "original contents")
	if err := os.Remove(renamed); err != nil {
		t.Fatal(err)
	}
	for _, token := range []UndoToken{move.UndoToken, rename.UndoToken, copyReceipt.UndoToken} {
		inverse, err := files.Undo(t.Context(), session, token)
		if err != nil || inverse.OperationID == "" || inverse.OperationID == token || inverse.UndoToken != inverse.OperationID {
			t.Fatalf("durable inverse receipt: %+v %v", inverse, err)
		}
		if replay, err := files.Undo(t.Context(), session, token); err != nil || replay != inverse {
			t.Fatalf("replay changed its inverse: %+v %v", replay, err)
		}
	}
	assertRecoveryBytes(t, source, "original contents")
	if _, err := os.Stat(copyReceipt.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("duplicate remained: %v", err)
	}
	// A directory whose visible contents were edited must survive an undo.
	// Even after the copied entries have been undone, its mtime may differ.
	child := filepath.Join(newFolder.Path, "keep.txt")
	writeUndoFixture(t, child, "keep the new file")
	if _, err := files.Undo(t.Context(), session, newFolder.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("changed folder can be reverted: %v", err)
	}
	assertRecoveryBytes(t, child, "keep the new file")
	var rows []operationHistoryRow
	if err := files.walkOperationHistory(t.Context(), session, func(row operationHistoryRow) error {
		rows = append(rows, row)
		return nil
	}); err != nil || len(rows) != 6 {
		t.Fatalf("persistent operation history: %+v %v", rows, err)
	}
	for _, row := range rows {
		if row.Action != NewFolder && row.UndoOf == "" && (row.UndoAvailable || row.UndoneAt < row.CreatedAt || row.InverseID == "") {
			t.Fatalf("missing terminal undo state: %+v", row)
		}
	}
}

func TestDurableFileOperationRefusesChangedCopyAndRestoresEmptyNewFolder(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "verify-operation", root)
	files := NewFiles(state)
	original := filepath.Join(root.Path, "source.txt")
	writeUndoFixture(t, original, "original")
	receipt := requireUndoReceipt(t, files, FileRequest{Action: Copy, Session: session, SourceRoot: root,
		DestinationRoot: root, Source: undoFixtureEntry(t, root, "source.txt"), Name: "copy.txt"})
	folder := requireUndoReceipt(t, files, FileRequest{Action: NewFolder, Session: session, DestinationRoot: root, Name: "Empty"})
	first, err := os.Stat(receipt.Path)
	if err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, receipt.Path, "replaced")
	if err := os.Chtimes(receipt.Path, first.ModTime(), first.ModTime()); err != nil {
		t.Fatal(err)
	}
	session.cancel()
	session = recoverySession(t, "verify-operation", root)
	files = NewFiles(state)
	if _, err := files.Undo(t.Context(), session, receipt.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("modified output passed the old undo receipt: %v", err)
	}
	assertRecoveryBytes(t, original, "original")
	assertRecoveryBytes(t, receipt.Path, "replaced")
	inverse, err := files.Undo(t.Context(), session, folder.UndoToken)
	if err != nil || !validRecoveryToken(inverse.UndoToken) || inverse.OperationID != inverse.UndoToken {
		t.Fatalf("empty folder inverse: %+v %v", inverse, err)
	}
	if _, err := os.Stat(folder.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty directory survived undo: %v", err)
	}
	restored, err := files.Undo(t.Context(), session, inverse.UndoToken)
	if err != nil || !validOperationToken(restored.OperationID) {
		t.Fatalf("could not restore the retained inverse: %+v %v", restored, err)
	}
	if info, err := os.Stat(folder.Path); err != nil || !info.IsDir() {
		t.Fatalf("retained empty folder was not restored: %v", err)
	}
}

func TestDurableFileOperationFinishesInterruptedRenameUndo(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "crash-operation", root)
	files := NewFiles(state)
	writeUndoFixture(t, filepath.Join(root.Path, "before.txt"), "rename content")
	receipt := requireUndoReceipt(t, files, FileRequest{Action: Rename, Session: session,
		SourceRoot: root, Source: undoFixtureEntry(t, root, "before.txt"), Name: "after.txt"})
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, session, receipt.UndoToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.linkMoveInverse(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	if err := moveUnoccupied(mount, "after.txt", mount, "before.txt"); err != nil {
		t.Fatal(err)
	}
	session.cancel()
	session = recoverySession(t, "crash-operation", root)
	files = NewFiles(state)
	undo, err := files.Undo(t.Context(), session, receipt.UndoToken)
	if err != nil || undo.Path != filepath.Join(root.Path, "before.txt") || undo.OperationID != record.InverseID {
		t.Fatalf("interrupted undo retry: %+v %v", undo, err)
	}
	assertRecoveryBytes(t, undo.Path, "rename content")
	if replay, err := files.Undo(t.Context(), session, receipt.UndoToken); err != nil || replay != undo {
		t.Fatalf("completed undo did not replay: %+v %v", replay, err)
	}
}

func TestDurableFileOperationFinishesInterruptedCopyUndo(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "interrupted-copy", root)
	files := NewFiles(state)
	original := filepath.Join(root.Path, "original.txt")
	writeUndoFixture(t, original, "saved copy")
	receipt := requireUndoReceipt(t, files, FileRequest{Action: Copy, Session: session,
		SourceRoot: root, DestinationRoot: root, Source: undoFixtureEntry(t, root, "original.txt"), Name: "copy.txt"})
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, session, receipt.UndoToken)
	if err != nil {
		t.Fatal(err)
	}
	output, name, err := record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	record.Stage = ".gasset-undo-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	stage, id, err := newRecoveryStage(output, record.Stage)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	record.StageID = id
	if err := record.beginUndo(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	if err := moveUnoccupied(output, name, stage, recoveryAsset); err != nil {
		t.Fatal(err)
	}
	session.cancel()
	session = recoverySession(t, "interrupted-copy", root)
	files = NewFiles(state)
	writeUndoFixture(t, original, "later source edits")
	writeUndoFixture(t, receipt.Path, "unrelated replacement")
	var row operationHistoryRow
	if err := files.walkOperationHistory(t.Context(), session, func(item operationHistoryRow) error {
		row = item
		return nil
	}); err != nil || !row.UndoPublished || row.UndoAvailable || row.UndoneAt != 0 {
		t.Fatalf("interrupted committed undo was absent in history: %+v %v", row, err)
	}
	if _, err := files.Undo(t.Context(), session, receipt.UndoToken); err != nil {
		t.Fatalf("interrupted undo could not complete: %v", err)
	}
	assertRecoveryBytes(t, original, "later source edits")
	assertRecoveryBytes(t, receipt.Path, "unrelated replacement")
}

func TestDurableFileOperationStageCleanup(t *testing.T) {
	for _, scenario := range []string{"late child", "already removed", "stage already removed", "output with prior identity"} {
		t.Run(scenario, func(t *testing.T) {
			root, state := undoFixtureRoot(t), t.TempDir()
			session := recoverySession(t, "stage-cleanup", root)
			files := NewFiles(state)
			receipt := requireUndoReceipt(t, files, FileRequest{Action: NewFolder, Session: session,
				DestinationRoot: root, Name: "Empty"})
			workspace, err := files.openRecovery(session, false)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			record, err := readOperationRecord(workspace, session, receipt.UndoToken)
			if err != nil {
				t.Fatal(err)
			}
			output, name, err := record.Output.open()
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			record.Stage = ".gasset-undo-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			stage, id, err := newRecoveryStage(output, record.Stage)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			record.StageID = id
			if err := record.beginUndo(t.Context(), workspace); err != nil {
				t.Fatal(err)
			}
			if err := moveUnoccupied(output, name, stage, recoveryAsset); err != nil {
				t.Fatal(err)
			}
			items, err := record.Result.verifiedItems(t.Context(), stage, recoveryAsset)
			if err != nil {
				t.Fatal(err)
			}
			lateChild := filepath.Join(root.Path, record.Stage, recoveryAsset, "later.txt")
			if scenario == "late child" {
				writeUndoFixture(t, lateChild, "created after verification")
				if err := record.finishUndoStage(t.Context(), workspace, output, stage, items); !errors.Is(err, ErrUndoChanged) {
					t.Fatalf("undo removed an unverified child or failed to report it: %v", err)
				}
			} else {
				record.StageCleanup = true
				if err := writeOperationRecord(t.Context(), workspace, record, true); err != nil {
					t.Fatal(err)
				}
				var err error
				if scenario == "output with prior identity" {
					err = moveUnoccupied(stage, recoveryAsset, output, name)
				} else {
					err = stage.Remove(recoveryAsset)
				}
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "stage already removed" {
					if err := removeEmptyRecoveryStage(output, stage, record.Stage, record.StageID); err != nil {
						t.Fatal(err)
					}
				}
			}
			replacement := receipt.Path
			if scenario == "output with prior identity" {
				replacement = filepath.Join(receipt.Path, "created-later.txt")
				if !record.Result.matchesIdentity(output, name) {
					t.Fatal("expected the live output to have the prior identity")
				}
			}
			writeUndoFixture(t, replacement, "unrelated replacement")
			session.cancel()
			session = recoverySession(t, "stage-cleanup", root)
			files = NewFiles(state)
			if err := files.walkOperationHistory(t.Context(), session, func(row operationHistoryRow) error {
				if !row.UndoPublished || row.UndoAvailable || row.UndoneAt != 0 {
					t.Fatalf("wrong pending cleanup state: %+v", row)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			_, err = files.Undo(t.Context(), session, receipt.UndoToken)
			if scenario == "late child" {
				if !errors.Is(err, ErrUndoChanged) {
					t.Fatalf("restart accepted partial cleanup: %v", err)
				}
				assertRecoveryBytes(t, lateChild, "created after verification")
			} else if err != nil {
				t.Fatalf("restart could not finish cleanup: %v", err)
			}
			current, err := readOperationRecord(workspace, session, receipt.UndoToken)
			if err != nil || (current.Undone == 0) != (scenario == "late child") {
				t.Fatalf("wrong terminal cleanup state: %+v %v", current, err)
			}
			assertRecoveryBytes(t, replacement, "unrelated replacement")
		})
	}
}

func TestDurableFileOperationRetainsEditedSourceCopyAndReplays(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "retained-copy", root)
	files := NewFiles(state)
	original := filepath.Join(root.Path, "source.txt")
	writeUndoFixture(t, original, "snapshot")
	copy := requireUndoReceipt(t, files, FileRequest{Action: Copy, Session: session, SourceRoot: root,
		DestinationRoot: root, Source: undoFixtureEntry(t, root, "source.txt"), Name: "copy.txt"})
	writeUndoFixture(t, original, "later source edit")

	inverse, err := files.Undo(t.Context(), session, copy.UndoToken)
	if err != nil || !validRecoveryToken(inverse.UndoToken) || inverse.OperationID != inverse.UndoToken {
		t.Fatalf("retain copied output: %+v %v", inverse, err)
	}
	if _, err := os.Stat(copy.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("copy still visible after undo: %v", err)
	}
	session.cancel()
	session = recoverySession(t, "retained-copy", root)
	files = NewFiles(state)

	writeUndoFixture(t, copy.Path, "independent replacement")
	if _, err := files.Undo(t.Context(), session, inverse.UndoToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore overwrote a new occupant: %v", err)
	}
	assertRecoveryBytes(t, copy.Path, "independent replacement")
	assertRecoveryBytes(t, original, "later source edit")
	if err := os.Remove(copy.Path); err != nil {
		t.Fatal(err)
	}
	restored, err := files.Undo(t.Context(), session, inverse.UndoToken)
	if err != nil || !validOperationToken(restored.OperationID) {
		t.Fatalf("could not restore the retained inverse: %+v %v", restored, err)
	}
	assertRecoveryBytes(t, copy.Path, "snapshot")
	assertRecoveryBytes(t, original, "later source edit")
	if replay, err := files.Undo(t.Context(), session, copy.UndoToken); err != nil || replay != inverse {
		t.Fatalf("forward replay did not return its original inverse: %+v %v", replay, err)
	}
	assertRecoveryBytes(t, copy.Path, "snapshot")
	page, err := files.OperationHistory(t.Context(), session, 0, "", false)
	if err != nil || len(page.Items) != 3 || page.Items[0].ID != restored.OperationID ||
		page.Items[0].UndoOf != inverse.OperationID || page.Items[1].UndoOf != copy.OperationID ||
		!page.Items[1].Undone || page.Items[1].UndoToken != "" ||
		page.Items[1].InverseID != restored.OperationID || page.Items[2].InverseID != inverse.OperationID {
		t.Fatalf("restore retained inverse history: %+v %v", page, err)
	}
}

func TestDurableFileOperationMoveInverseSurvivesForwardCommitInterruption(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "inverse-commit", root)
	files := NewFiles(state)
	writeUndoFixture(t, filepath.Join(root.Path, "before.txt"), "protected")
	forward := requireUndoReceipt(t, files, FileRequest{Action: Rename, Session: session, SourceRoot: root,
		Source: undoFixtureEntry(t, root, "before.txt"), Name: "after.txt"})
	undo, err := files.Undo(t.Context(), session, forward.UndoToken)
	if err != nil {
		t.Fatal(err)
	}

	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	record, err := readOperationRecord(workspace, session, forward.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	record.Undone = 0
	if err := writeOperationRecord(t.Context(), workspace, record, true); err != nil {
		t.Fatal(err)
	}
	workspace.Close()

	session.cancel()
	session = recoverySession(t, "inverse-commit", root)
	files = NewFiles(state)
	redo, err := files.Undo(t.Context(), session, undo.UndoToken)
	if err != nil || redo.OperationID == undo.OperationID || redo.Path != forward.Path {
		t.Fatalf("inverse move could not be undone: %+v %v", redo, err)
	}
	assertRecoveryBytes(t, forward.Path, "protected")

	lookup, err := files.OperationReceipt(t.Context(), session, forward.OperationID, false)
	if err != nil || len(lookup.Items) != 1 || lookup.Items[0].InverseID != undo.OperationID || !lookup.Items[0].Undone {
		t.Fatalf("already-published inverse missing: %+v %v", lookup, err)
	}
	if replay, err := files.Undo(t.Context(), session, forward.UndoToken); err != nil || replay != undo {
		t.Fatalf("forward retry should return its existing inverse: %+v %v", replay, err)
	}
	assertRecoveryBytes(t, forward.Path, "protected")
	if _, err := os.Stat(undo.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("retry applied the existing inverse again: %v", err)
	}
}
