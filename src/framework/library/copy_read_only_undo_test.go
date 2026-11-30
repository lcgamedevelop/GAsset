package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func readOnlyCopySource(t *testing.T, root Root) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix directory permission semantics")
	}
	name := "source"
	parent := filepath.Join(root.Path, name, "restricted")
	if err := os.MkdirAll(filepath.Join(parent, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, filepath.Join(parent, "kept.txt"), "read-only tree")
	if err := os.Chmod(parent, 0o550); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o750) })
	return name
}

func TestReadOnlyDirectoryPasteUndo(t *testing.T) {
	root := undoFixtureRoot(t)
	name := readOnlyCopySource(t, root)
	session := recoverySession(t, "read-only-paste", root)
	state := t.TempDir()
	files := NewFiles(state)
	source, err := CaptureImportSource(filepath.Join(root.Path, name))
	if err != nil {
		t.Fatal(err)
	}
	target, err := session.CaptureImportTarget(t.Context(), ViewState{RootID: root.ID}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	pasted, err := files.PasteSelection(t.Context(), source, target, Copy, true)
	if err != nil || pasted.UndoToken == "" {
		t.Fatalf("paste did not return an undo token: %+v %v", pasted, err)
	}
	pastedRestricted := filepath.Join(pasted.Path, "restricted")
	t.Cleanup(func() { _ = os.Chmod(pastedRestricted, 0o750) })
	requireReadOnlyMode(t, pastedRestricted)
	inverse, err := files.Undo(t.Context(), session, pasted.UndoToken)
	if err != nil || inverse.UndoToken == "" {
		t.Fatalf("retained paste undo = %+v %v", inverse, err)
	}
	protected := filepath.Join(state, recoveryStore, session.Workspace.ID, string(inverse.UndoToken), recoveryAsset, "restricted")
	t.Cleanup(func() { _ = os.Chmod(protected, 0o750) })
	requireReadOnlyMode(t, protected)
	assertRecoveryBytes(t, filepath.Join(protected, "kept.txt"), "read-only tree")
	if _, err := os.Lstat(pasted.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("paste undo kept the published copy: %v", err)
	}
	entries, err := os.ReadDir(root.Path)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("paste undo left a temporary directory: %v %v", entries, err)
	}
	requireReadOnlyMode(t, filepath.Join(root.Path, name, "restricted"))
	assertRecoveryBytes(t, filepath.Join(root.Path, name, "restricted", "kept.txt"), "read-only tree")
}

func TestReadOnlyDirectoryCopyRetainedUndoAcrossVolumes(t *testing.T) {
	state := t.TempDir()
	root := crossVolumeTestRoot(t, state)
	name := readOnlyCopySource(t, root)
	session := recoverySession(t, "read-only-retention", root)
	files := NewFiles(state)
	copied := requireUndoReceipt(t, files, FileRequest{Action: Copy, Session: session, SourceRoot: root,
		DestinationRoot: root, Source: undoFixtureEntry(t, root, name), Name: "copy"})
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(copied.Path, "restricted"), 0o750)
	})
	requireReadOnlyMode(t, filepath.Join(copied.Path, "restricted"))
	inverse, err := files.Undo(t.Context(), session, copied.UndoToken)
	if err != nil || inverse.UndoToken == "" {
		t.Fatalf("retained undo = %+v %v", inverse, err)
	}
	slot := filepath.Join(state, recoveryStore, session.Workspace.ID, string(inverse.UndoToken))
	protected := filepath.Join(slot, recoveryAsset, "restricted")
	t.Cleanup(func() {
		_ = os.Chmod(protected, 0o750)
		_ = os.Chmod(filepath.Join(slot, "restored-backup", "restricted"), 0o750)
	})
	requireReadOnlyMode(t, protected)
	assertRecoveryBytes(t, filepath.Join(protected, "kept.txt"), "read-only tree")
	entries, err := os.ReadDir(root.Path)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("cross-volume undo left a temporary directory: %v %v", entries, err)
	}
	if _, err := files.Undo(t.Context(), session, inverse.UndoToken); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(slot, "restored-backup")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cross-volume restore left a temporary backup: %v", err)
	}
	requireReadOnlyMode(t, filepath.Join(copied.Path, "restricted"))
	assertRecoveryBytes(t, filepath.Join(copied.Path, "restricted", "kept.txt"), "read-only tree")
	requireReadOnlyMode(t, filepath.Join(root.Path, name, "restricted"))
}

func TestReadOnlyDirectoryCopyDeleteRestoreAcrossVolumes(t *testing.T) {
	state := t.TempDir()
	root := crossVolumeTestRoot(t, state)
	name := readOnlyCopySource(t, root)
	session := recoverySession(t, "read-only-delete", root)
	files := NewFiles(state)
	copied := requireUndoReceipt(t, files, FileRequest{Action: Copy, Session: session, SourceRoot: root,
		DestinationRoot: root, Source: undoFixtureEntry(t, root, name), Name: "copy"})
	restricted := filepath.Join(copied.Path, "restricted")
	t.Cleanup(func() { _ = os.Chmod(restricted, 0o750) })
	requireReadOnlyMode(t, restricted)
	before, err := os.Stat(restricted)
	if err != nil {
		t.Fatal(err)
	}
	deleted := deleteFixture(t, files, session, root, "copy", Delete)
	slot := filepath.Join(state, recoveryStore, session.Workspace.ID, string(deleted.UndoToken))
	protected := filepath.Join(slot, recoveryAsset, "restricted")
	t.Cleanup(func() {
		_ = os.Chmod(protected, 0o750)
		_ = os.Chmod(filepath.Join(slot, "restored-backup", "restricted"), 0o750)
	})
	requireReadOnlyMode(t, protected)
	assertRecoveryBytes(t, filepath.Join(protected, "kept.txt"), "read-only tree")
	entries, err := os.ReadDir(root.Path)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("cross-volume delete left a temporary directory: %v %v", entries, err)
	}
	if _, err := files.Undo(t.Context(), session, deleted.UndoToken); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(slot, "restored-backup")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cross-volume restore left a temporary backup: %v", err)
	}
	requireReadOnlyMode(t, restricted)
	after, err := os.Stat(restricted)
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("restore changed directory mtime: %v %v", after, err)
	}
	assertRecoveryBytes(t, filepath.Join(restricted, "kept.txt"), "read-only tree")
	requireReadOnlyMode(t, filepath.Join(root.Path, name, "restricted"))
}

func TestReadOnlyUndoPreservesLateChildAndDirectoryMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix directory permission semantics")
	}
	stagePath := t.TempDir()
	parentPath := filepath.Join(stagePath, "restricted")
	childPath := filepath.Join(parentPath, "expected")
	if err := os.MkdirAll(childPath, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parentPath, 0o550); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parentPath, 0o750) })
	parent, err := os.OpenRoot(parentPath)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	parentInfo, err := parent.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	childInfo, err := parent.Lstat("expected")
	if err != nil {
		t.Fatal(err)
	}
	late := filepath.Join(childPath, "new.txt")
	writeUndoFixture(t, late, "created after verification")
	volume, err := recoveryVolume(parent, ".")
	if err != nil {
		t.Fatal(err)
	}
	err = removeOperationItem(t.Context(), parent, "expected", volume, parentInfo, undoItem{info: childInfo}, &undoFileHasher{})
	if !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("cleanup accepted unexpected directory contents: %v", err)
	}
	assertRecoveryBytes(t, late, "created after verification")
	requireReadOnlyMode(t, parentPath)
}

func TestOperationCleanupChecksBytesIdentityAndVolume(t *testing.T) {
	for _, change := range []string{"same-size overwrite", "same-content replacement", "different volume"} {
		t.Run(change, func(t *testing.T) {
			const name = "member.txt"
			parent, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			if err := parent.WriteFile(name, []byte("saved"), 0o600); err != nil {
				t.Fatal(err)
			}
			items, err := captureUndoItems(t.Context(), parent, name)
			if err != nil {
				t.Fatal(err)
			}
			volume, err := recoveryVolume(parent, ".")
			if err != nil {
				t.Fatal(err)
			}
			contents := "saved"
			switch change {
			case "same-size overwrite":
				contents = "edits"
				if err := parent.WriteFile(name, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			case "same-content replacement":
				if err := parent.Rename(name, "retained-original.txt"); err != nil {
					t.Fatal(err)
				}
				if err := parent.WriteFile(name, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			case "different volume":
				volume += "-different"
			}
			mtime := items[0].info.ModTime()
			if err := parent.Chtimes(name, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			var hasher undoFileHasher
			if err := removeOperationItem(t.Context(), parent, name, volume, nil, items[0], &hasher); !errors.Is(err, ErrUndoChanged) {
				t.Fatalf("cleanup accepted a changed member: %v", err)
			}
			data, err := parent.ReadFile(name)
			if err != nil || string(data) != contents {
				t.Fatalf("cleanup changed member to %q: %v", data, err)
			}
		})
	}
}

func requireReadOnlyMode(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o550 {
		t.Fatalf("directory %s has mode %o, want 550", path, info.Mode().Perm())
	}
}
