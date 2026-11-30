package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestFileRecoveryRestoreReceiptResumesAcrossRestart(t *testing.T) {
	for _, cross := range []bool{false, true} {
		name := "same-volume"
		if cross {
			name = "cross-volume"
		}
		t.Run(name, func(t *testing.T) {
			state := t.TempDir()
			var root Root
			if cross {
				root = crossVolumeTestRoot(t, state)
			} else {
				root = undoFixtureRoot(t)
			}
			files := NewFiles(state)
			session := recoverySession(t, "restore-replay", root)
			filename := "restored.txt"
			path := filepath.Join(root.Path, filename)
			writeUndoFixture(t, path, "protected bytes\x00\xff")
			deletion := deleteFixture(t, files, session, root, filename, Trash)
			id := publishRestoreBeforeReceipt(t, files, session, deletion.UndoToken)

			session.cancel()
			session = recoverySession(t, "restore-replay", root)
			files = NewFiles(state)
			history, err := files.OperationReceipt(t.Context(), session, deletion.UndoToken, true)
			if err != nil || len(history.Items) != 1 || !history.Items[0].UndoPending ||
				history.Items[0].UndoToken != deletion.UndoToken || history.Items[0].InverseID != "" {
				t.Fatalf("published restore was not retryable before receipt: %+v %v", history, err)
			}
			restored, err := files.Undo(t.Context(), session, deletion.UndoToken)
			if err != nil || restored.OperationID != id || restored.UndoToken != id || restored.Path != path {
				t.Fatalf("restore did not resume at its reserved ID: %+v %v", restored, err)
			}
			assertRecoveryBytes(t, path, "protected bytes\x00\xff")
			history, err = files.OperationHistory(t.Context(), session, 0, "", false)
			if err != nil || len(history.Items) != 2 || history.Items[0].ID != id ||
				history.Items[0].Action != Restore || history.Items[0].UndoOf != deletion.UndoToken ||
				history.Items[0].RootID != root.ID || history.Items[0].Path != filename ||
				history.Items[0].SourceRootID != "" || history.Items[0].SourcePath != "" ||
				history.Items[1].Action != Trash || history.Items[1].InverseID != id || !history.Items[1].Undone {
				t.Fatalf("history lost the trash and restore relationship: %+v %v", history, err)
			}

			redo, err := files.Undo(t.Context(), session, id)
			if err != nil || !validRecoveryToken(redo.UndoToken) {
				t.Fatalf("restore redo did not retain the output: %+v %v", redo, err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("redo left the restored output in place: %v", err)
			}
			session.cancel()
			session = recoverySession(t, "restore-replay", root)
			files = NewFiles(state)
			if replay, err := files.Undo(t.Context(), session, deletion.UndoToken); err != nil || replay != restored {
				t.Fatalf("replaying the already-completed restore changed its result: %+v %v", replay, err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("replaying an old token re-applied its mutation: %v", err)
			}
			final, err := files.Undo(t.Context(), session, redo.UndoToken)
			if err != nil || !validOperationToken(final.OperationID) || final.OperationID == id {
				t.Fatalf("restore of the new retention did not get a fresh receipt: %+v %v", final, err)
			}
			assertRecoveryBytes(t, path, "protected bytes\x00\xff")
		})
	}
}

func TestFileRecoveryRestoreReceiptSurvivesOwnerCommitInterruption(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	files := NewFiles(state)
	session := recoverySession(t, "restore-owner", root)
	name := "original.txt"
	path := filepath.Join(root.Path, name)
	writeUndoFixture(t, path, "original")
	deletion := deleteFixture(t, files, session, root, name, Delete)
	id := publishRestoreBeforeReceipt(t, files, session, deletion.UndoToken)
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
	before, err := readRecovery(slot, session, deletion.UndoToken)
	if err != nil {
		t.Fatal(err)
	}
	published, err := files.Undo(t.Context(), session, deletion.UndoToken)
	if err != nil || published.OperationID != id {
		t.Fatalf("restore receipt: %+v %v", published, err)
	}
	if err := writeRecoveryRecord(t.Context(), slot, before, true); err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, path, "later edit")
	session.cancel()
	session = recoverySession(t, "restore-owner", root)
	files = NewFiles(state)
	history, err := files.OperationReceipt(t.Context(), session, deletion.UndoToken, false)
	if err != nil || len(history.Items) != 1 || history.Items[0].InverseID != id || !history.Items[0].Undone ||
		history.Items[0].UndoPending || history.Items[0].UndoToken != "" {
		t.Fatalf("committed restore was absent after parent receipt interruption: %+v %v", history, err)
	}
	if replay, err := files.Undo(t.Context(), session, deletion.UndoToken); err != nil || replay != published {
		t.Fatalf("did not replay the committed receipt: %+v %v", replay, err)
	}
	if _, err := files.Undo(t.Context(), session, id); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("restore redo accepted changed bytes: %v", err)
	}
	assertRecoveryBytes(t, path, "later edit")
}

func TestFileRecoveryRestoreReceiptRejectsChangedSameVolumeWitness(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	files := NewFiles(state)
	session := recoverySession(t, "restore-witness", root)
	const name = "asset.txt"
	path := filepath.Join(root.Path, name)
	writeUndoFixture(t, path, "original")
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
	items, err := record.verifiedAssetItems(t.Context(), slot, recoveryAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.prepareRestore(t.Context(), slot, items); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(state, recoveryStore, session.Workspace.ID, string(deletion.UndoToken), recoveryAsset)
	writeUndoFixture(t, held, "modified")
	stamp := items[0].info.ModTime()
	if err := slot.Chtimes(recoveryAsset, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := checkedIdentity(slot, recoveryAsset, items[0].info, true); err != nil {
		t.Fatalf("fixture did not preserve same inode, size and mtime: %v", err)
	}
	parent, native, err := record.restoreLocation().open()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if err := moveUnoccupied(slot, recoveryAsset, parent, native); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot)); err != nil {
		t.Fatal(err)
	}
	partial := record.restoreReceipt()
	if err := recordRestoreResult(t.Context(), workspace, slot, parent, session, deletion.UndoToken, partial, nil, items); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("same-volume verification committed mismatched bytes: %v", err)
	}
	if page, err := files.OperationReceipt(t.Context(), session, partial.OperationID, false); err != nil || len(page.Items) != 0 {
		t.Fatalf("an inverse was published for changed bytes: %+v %v", page, err)
	}
	if replay, err := files.Undo(t.Context(), session, deletion.UndoToken); !errors.Is(err, ErrUndoChanged) || replay.OperationID != "" {
		t.Fatalf("restart path accepted mismatched bytes: %+v %v", replay, err)
	}
	assertRecoveryBytes(t, path, "modified")
}

func publishRestoreBeforeReceipt(t *testing.T, files *Files, session *Session, token UndoToken) UndoToken {
	t.Helper()
	workspace, err := files.openRecovery(session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	record, err := readRecovery(slot, session, token)
	if err != nil {
		t.Fatal(err)
	}
	items, err := record.verifiedAssetItems(t.Context(), slot, recoveryAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.prepareRestore(t.Context(), slot, items); err != nil {
		t.Fatal(err)
	}
	parent, name, err := record.restoreLocation().open()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if record.Cross == nil {
		err = moveUnoccupied(slot, recoveryAsset, parent, name)
	} else {
		_, err = record.restoreAcrossVolumes(t.Context(), session, parent, slot, name, record.restoreReceipt())
	}
	if err != nil {
		t.Fatal(err)
	}
	return record.RestoreID
}
