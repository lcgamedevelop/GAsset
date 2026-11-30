package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func blockReplaceJournalSync(t *testing.T, workspace *os.Root) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an enforced directory sync permission failure")
	}
	restore := func() {
		if err := os.Chmod(workspace.Name(), 0o700); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(restore)
	// Individual journal files remain readable through the held root.
	// Opening the directory to sync its names is denied.
	if err := os.Chmod(workspace.Name(), 0o300); err != nil {
		t.Fatal(err)
	}
	if err := syncRecoveryDirectory(workspace); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("the fixture did not deny directory sync: %v", err)
	}
	return restore
}

func TestWorkspaceSourceEditRequiresDurableDraftBeforePublication(t *testing.T) {
	fixture := newSourceEditFixture(t)
	workspace, err := fixture.files.openRecovery(fixture.session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	const key = "pending edit journal sync"
	id := sourceEditID(fixture.session, key)
	record, err := fixture.files.prepareWorkspaceEditTarget(t.Context(), fixture.session, workspace,
		sourceEditTarget{root: fixture.root, relative: editRelative}, fixture.initial.Revision,
		[]byte(editAfter), maxReplaceUndoBytes, key, id)
	if err != nil {
		t.Fatal(err)
	}
	restore := blockReplaceJournalSync(t, workspace)
	pending, err := readOperationRecord(workspace, fixture.session, id)
	if err != nil || pending.Published || pending.ID != id {
		t.Fatalf("the pending record was not visible: %+v %v", pending, err)
	}
	if _, err := readReplaceBody(t.Context(), workspace, id, pending.Replace.PreviousDigest); err != nil {
		t.Fatal(err)
	}
	if published, err := pending.publishWorkspaceEdit(t.Context(), fixture.session, workspace,
		pending.editPlacement()); published || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unsynced edit published: %t %v", published, err)
	}
	verifyPendingReplaceStage(t, fixture.path, record.Edit.Stage, editBefore, editAfter)
	restore()
	snapshot := fixture.save(t, fixture.initial.Revision, editAfter, key)
	if snapshot.Receipt.OperationID != id {
		t.Fatal("retry did not preserve the reserved save ID")
	}
}

func TestReplaceInverseRequiresDurableDraftBeforePublication(t *testing.T) {
	fixture := newReplaceUndoFixture(t)
	workspace, err := fixture.files.openRecovery(fixture.session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	output, name, err := fixture.record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stage, err := fixture.record.openReplaceStage(t.Context(), workspace, output)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	inverse, err := fixture.record.prepareReplaceInverse(t.Context(), workspace, output, stage, name, []byte(testReplacePrevious))
	if err != nil {
		t.Fatal(err)
	}
	restore := blockReplaceJournalSync(t, workspace)
	pending, err := fixture.record.knownReplaceInverse(workspace, fixture.session)
	if err != nil || pending.Published || pending.ID != inverse.ID {
		t.Fatalf("the pending inverse was not visible: %+v %v", pending, err)
	}
	if _, err := readReplaceBody(t.Context(), workspace, pending.ID, pending.Replace.PreviousDigest); err != nil {
		t.Fatal(err)
	}
	if receipt, err := fixture.record.publishReplaceInverse(t.Context(), fixture.session, workspace, output, stage,
		name, pending); receipt.Path != "" || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unsynced inverse published: %+v %v", receipt, err)
	}
	verifyPendingReplaceStage(t, fixture.path, fixture.record.Replace.Stage, testReplaceCurrent, testReplacePrevious)
	restore()
	receipt, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID)
	if err != nil || receipt.OperationID != inverse.ID {
		t.Fatalf("retry did not preserve the reserved inverse: %+v %v", receipt, err)
	}
}

func verifyPendingReplaceStage(t *testing.T, live, stage, current, replacement string) {
	t.Helper()
	assertRecoveryBytes(t, live, current)
	directory := filepath.Join(filepath.Dir(live), stage)
	assertRecoveryBytes(t, filepath.Join(directory, replaceCandidate), replacement)
	if _, err := os.Lstat(filepath.Join(directory, replaceBackup)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an unsynced publication retired the original: %v", err)
	}
}
