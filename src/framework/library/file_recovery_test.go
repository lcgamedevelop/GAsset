package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func recoverySession(t *testing.T, id string, root Root) *Session {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	return &Session{
		Workspace: Workspace{ID: id, Roots: []Root{root}},
		Context:   ctx,
		cancel:    cancel,
	}
}

func deleteFixture(t *testing.T, files *Files, session *Session, root Root, location string, action Action) Receipt {
	t.Helper()
	return requireUndoReceipt(t, files, FileRequest{Action: action, Session: session, SourceRoot: root,
		Source: undoFixtureEntry(t, root, location)})
}

func assertRecoveryBytes(t *testing.T, path, expected string) {
	t.Helper()
	bytes, err := os.ReadFile(path)
	if err != nil || string(bytes) != expected {
		t.Fatalf("file %q: bytes %q, error %v", path, bytes, err)
	}
}

func TestFileRecoveryRestartsAndPreservesConflict(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "workspace", root)
	files := NewFiles(state)
	firstName, secondName := "first.txt", "second.txt"
	firstPath, secondPath := filepath.Join(root.Path, firstName), filepath.Join(root.Path, secondName)
	writeUndoFixture(t, firstPath, "first content")
	writeUndoFixture(t, secondPath, "second content\x00")
	first := deleteFixture(t, files, session, root, firstName, Trash)
	second := deleteFixture(t, files, session, root, secondName, Delete)
	if first.Action != Trash || second.Action != Delete || second.Path != secondPath {
		t.Fatalf("unexpected staged receipts: %+v %+v", first, second)
	}
	asset := filepath.Join(state, recoveryStore, session.Workspace.ID, string(second.UndoToken), recoveryAsset)
	assertRecoveryBytes(t, asset, "second content\x00")
	journal := filepath.Join(filepath.Dir(asset), recoveryManifest)
	prepared, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(secondPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source remained visible: %v", err)
	}
	session.cancel()

	reopened := recoverySession(t, "workspace", root)
	restarted := NewFiles(state)
	scope := recoverySession(t, "other-workspace", root)
	if _, err := restarted.Undo(t.Context(), scope, second.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("other workspace can restore: %v", err)
	}
	if _, err := restarted.Undo(t.Context(), session, second.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("closed session can restore: %v", err)
	}
	if got, err := restarted.LastRecovery(t.Context(), reopened); err != nil || got != second.UndoToken {
		t.Fatalf("latest across restart: %q, %v", got, err)
	}
	writeUndoFixture(t, secondPath, "user replacement")
	if _, err := restarted.Undo(t.Context(), reopened, second.UndoToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore overwrote an occupied original location: %v", err)
	}
	assertRecoveryBytes(t, asset, "second content\x00")
	assertRecoveryBytes(t, secondPath, "user replacement")
	if err := os.Remove(secondPath); err != nil {
		t.Fatal(err)
	}
	result, err := restarted.Undo(t.Context(), reopened, second.UndoToken)
	if err != nil || result.Action != Undo || result.Path != secondPath {
		t.Fatalf("restore: %+v, %v", result, err)
	}
	assertRecoveryBytes(t, secondPath, "second content\x00")
	if replay, err := restarted.Undo(t.Context(), reopened, second.UndoToken); err != nil || replay != result ||
		!validOperationToken(replay.OperationID) {
		t.Fatalf("consumed deletion did not replay its original restore receipt: %+v %v", replay, err)
	}
	// An interrupted delete can leave its journal before publishing the
	// asset. An interrupted restore can leave it after moving the asset back.
	if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, prepared, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.LastRecovery(t.Context(), reopened); err != nil || got != first.UndoToken {
		t.Fatalf("older recovery: %q, %v", got, err)
	}
	if _, err := restarted.Undo(t.Context(), reopened, second.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("journal without a staged object can undo: %v", err)
	}
	assertRecoveryBytes(t, secondPath, "second content\x00")
	if _, err := restarted.Undo(t.Context(), reopened, first.UndoToken); err != nil {
		t.Fatal(err)
	}
	assertRecoveryBytes(t, firstPath, "first content")
	if _, err := restarted.LastRecovery(t.Context(), reopened); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("completed journal appeared recoverable: %v", err)
	}
}

func TestFileRecoveryRejectsReplacedSelection(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "workspace", root)
	path := filepath.Join(root.Path, "selected.txt")
	writeUndoFixture(t, path, "selected")
	selection, err := CaptureImportSource(path)
	if err != nil {
		t.Fatal(err)
	}
	selection.session = session
	entry := undoFixtureEntry(t, root, "selected.txt")
	if err := os.Rename(path, filepath.Join(root.Path, "previous.txt")); err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, path, "replaced")
	if err := os.Chtimes(path, selection.info.ModTime(), selection.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	files := NewFiles(state)
	_, err = files.Execute(t.Context(), FileRequest{Action: Delete, Session: session, SourceRoot: root, Source: entry, SourceSelection: selection})
	if !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("replacement after confirmation was deleted: %v", err)
	}
	assertRecoveryBytes(t, path, "replaced")
	assertRecoveryBytes(t, filepath.Join(root.Path, "previous.txt"), "selected")
	if _, err := files.LastRecovery(t.Context(), session); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("failed request published a receipt: %v", err)
	}
}

func TestFileRecoveryChecksStoredDirectoryAndParent(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "workspace", root)
	store := NewFiles(state)
	parent := filepath.Join(root.Path, "Parent")
	source := filepath.Join(parent, "Sample")
	if err := os.MkdirAll(filepath.Join(source, "Empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, filepath.Join(source, "图.asset"), "original")
	receipt := deleteFixture(t, store, session, root, "Parent/Sample", Delete)
	asset := filepath.Join(state, recoveryStore, session.Workspace.ID, string(receipt.UndoToken), recoveryAsset, "图.asset")
	info, err := os.Stat(asset)
	if err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, asset, "modified")
	if err := os.Chtimes(asset, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Undo(t.Context(), session, receipt.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("changed recovery bytes restored: %v", err)
	}
	assertRecoveryBytes(t, asset, "modified")
	writeUndoFixture(t, asset, "original")
	if err := os.Chtimes(asset, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	originalParent := filepath.Join(root.Path, "Original parent")
	if err := os.Rename(parent, originalParent); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Undo(t.Context(), session, receipt.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("replaced parent accepted: %v", err)
	}
	assertRecoveryBytes(t, asset, "original")
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(originalParent, parent); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Undo(t.Context(), session, receipt.UndoToken); err != nil {
		t.Fatal(err)
	}
	assertRecoveryBytes(t, filepath.Join(source, "图.asset"), "original")
	if _, err := os.Stat(filepath.Join(source, "Empty")); err != nil {
		t.Fatal(err)
	}
}

func TestFileRecoveryRejectsStorageInsideSource(t *testing.T) {
	root := undoFixtureRoot(t)
	session := recoverySession(t, "workspace", root)
	state := filepath.Join(root.Path, "Parent", "State")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root.Path, "Parent")
	writeUndoFixture(t, filepath.Join(source, "asset.txt"), "original")
	store := NewFiles(state)
	if _, err := store.Execute(t.Context(), FileRequest{Action: Delete, Session: session, SourceRoot: root,
		Source: undoFixtureEntry(t, root, "Parent")}); err == nil {
		t.Fatal("deleted a parent of the app recovery storage")
	}
	assertRecoveryBytes(t, filepath.Join(source, "asset.txt"), "original")
	if _, err := os.Lstat(filepath.Join(state, recoveryStore)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unsafe deletion created a recovery directory: %v", err)
	}
}
