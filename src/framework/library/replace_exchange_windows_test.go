package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsReplaceRetriesAfterSharingDeniesRename(t *testing.T) {
	fixture := newSourceEditFixture(t)
	oldInfo, err := os.Stat(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	// An external reader allows other readers and writers, but denies new
	// DELETE access. Windows also requires DELETE access for renaming.
	reader, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if reader != windows.InvalidHandle {
			_ = windows.CloseHandle(reader)
		}
	}()

	const key = "windows replace with shared reader"
	saved, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root, editRelative,
		fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, key)
	if saved.Receipt != nil || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("a sharing conflict unexpectedly published the edit: receipt=%+v error=%v", saved.Receipt, err)
	}
	assertRecoveryBytes(t, fixture.path, editBefore)
	blockedInfo, err := os.Stat(fixture.path)
	if err != nil || !os.SameFile(oldInfo, blockedInfo) {
		t.Fatalf("the sharing conflict displaced the original live file: %v", err)
	}

	id := sourceEditID(fixture.session, key)
	workspace, err := fixture.files.openRecovery(fixture.session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	pending, err := readOperationRecord(workspace, fixture.session, id)
	if err != nil || pending.Published || pending.Edit == nil {
		t.Fatalf("the sharing conflict lost the pending record: %+v %v", pending, err)
	}
	stage := filepath.Join(fixture.root.Path, pending.Edit.Stage)
	assertRecoveryBytes(t, filepath.Join(stage, replaceCandidate), editAfter)
	if _, err := os.Lstat(filepath.Join(stage, replaceBackup)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the sharing conflict left a retired original: %v", err)
	}

	if err := windows.CloseHandle(reader); err != nil {
		t.Fatal(err)
	}
	reader = windows.InvalidHandle
	fixture = fixture.restart(t)
	retried := fixture.save(t, fixture.initial.Revision, editAfter, key)
	if retried.Receipt.OperationID != id {
		t.Fatal("retry changed the reserved operation ID")
	}
	assertRecoveryBytes(t, fixture.path, editAfter)
	inverse, err := fixture.files.Undo(t.Context(), fixture.session, id)
	if err != nil || inverse.UndoToken == "" {
		t.Fatalf("undo after sharing conflict: %+v %v", inverse, err)
	}
	assertRecoveryBytes(t, fixture.path, editBefore)
	fixture = fixture.restart(t)
	replay, err := fixture.files.Undo(t.Context(), fixture.session, id)
	if err != nil || replay != inverse {
		t.Fatalf("restart changed the inverse receipt: %+v %v", replay, err)
	}
	assertRecoveryBytes(t, fixture.path, editBefore)
}
