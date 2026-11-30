package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func undoFixtureRoot(t *testing.T) Root {
	t.Helper()
	root, err := openFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root.Root
}

func writeUndoFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func undoFixtureEntry(t *testing.T, root Root, relative string) Entry {
	t.Helper()
	name := filepath.FromSlash(relative)
	info, err := os.Lstat(filepath.Join(root.Path, name))
	if err != nil {
		t.Fatal(err)
	}
	return Entry{RootID: root.ID, Relative: relative, Name: info.Name(), Directory: info.IsDir(),
		Modified: info.ModTime().UnixNano(), Size: info.Size()}
}

func requireUndoReceipt(t *testing.T, files *Files, request FileRequest) Receipt {
	t.Helper()
	receipt, err := files.Execute(t.Context(), request)
	if err != nil || receipt.UndoToken == "" {
		t.Fatalf("execute %s: receipt=%+v error=%v", request.Action, receipt, err)
	}
	return receipt
}

func TestFileUndoNewFolderAndConcurrentRetry(t *testing.T) {
	root := undoFixtureRoot(t)
	files := &Files{}
	receipt := requireUndoReceipt(t, files, FileRequest{Action: NewFolder, DestinationRoot: root, Name: "Created"})
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		workers.Go(func() {
			reversed, err := files.Undo(t.Context(), nil, receipt.UndoToken)
			if err == nil && (reversed.Action != Undo || reversed.Path != receipt.Path) {
				t.Errorf("undo receipt=%+v", reversed)
			}
			results <- err
		})
	}
	workers.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrUndoUnavailable) {
			t.Fatalf("concurrent undo: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("undo succeeded %d times", successes)
	}
	if _, err := os.Stat(receipt.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("folder still exists: %v", err)
	}
}

func TestFileUndoMoveRenameAndOccupiedSource(t *testing.T) {
	source, destination := undoFixtureRoot(t), undoFixtureRoot(t)
	files := &Files{}
	old := filepath.Join(source.Path, "before.txt")
	writeUndoFixture(t, old, "original")
	rename := requireUndoReceipt(t, files, FileRequest{Action: Rename, SourceRoot: source,
		Source: undoFixtureEntry(t, source, "before.txt"), Name: "renamed.txt"})
	writeUndoFixture(t, old, "replacement")
	if _, err := files.Undo(t.Context(), nil, rename.UndoToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("undo overwrote occupied source: %v", err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	move := requireUndoReceipt(t, files, FileRequest{Action: Move, SourceRoot: source,
		Source: undoFixtureEntry(t, source, "renamed.txt"), DestinationRoot: destination})
	if receipt, err := files.Undo(t.Context(), nil, move.UndoToken); err != nil || receipt.Path != rename.Path {
		t.Fatalf("move undo: receipt=%+v error=%v", receipt, err)
	}
	if receipt, err := files.Undo(t.Context(), nil, rename.UndoToken); err != nil || receipt.Path != old {
		t.Fatalf("rename undo: receipt=%+v error=%v", receipt, err)
	}
	if data, err := os.ReadFile(old); err != nil || string(data) != "original" {
		t.Fatalf("restored bytes=%q error=%v", data, err)
	}
}

func TestFileUndoCopyVerifiesRecursiveContent(t *testing.T) {
	root := undoFixtureRoot(t)
	files := &Files{}
	dir := filepath.Join(root.Path, "source")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	relative := filepath.Join("nested", "asset.txt")
	original := filepath.Join(dir, relative)
	writeUndoFixture(t, original, "one")
	request := FileRequest{Action: Copy, SourceRoot: root, DestinationRoot: root,
		Source: undoFixtureEntry(t, root, "source"), Name: "copy"}
	copyReceipt := requireUndoReceipt(t, files, request)
	checkChanged := func(path string) {
		t.Helper()
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		writeUndoFixture(t, path, "two")
		if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
		if _, err := files.Undo(t.Context(), nil, copyReceipt.UndoToken); !errors.Is(err, ErrUndoChanged) {
			t.Fatalf("undo accepted rewritten bytes at %s: %v", path, err)
		}
		if data, err := os.ReadFile(filepath.Join(copyReceipt.Path, relative)); err != nil || len(data) != 3 {
			t.Fatalf("undo lost copy: %q %v", data, err)
		}
		writeUndoFixture(t, path, "one")
		if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	checkChanged(original)
	checkChanged(filepath.Join(copyReceipt.Path, relative))
	mount, err := os.OpenRoot(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	originalItems, err := captureUndoItems(t.Context(), mount, "source")
	if err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, filepath.Join(copyReceipt.Path, relative), "two")
	if captured := captureUndoCopy(t.Context(), mount, filepath.Base(copyReceipt.Path), originalItems); captured != nil {
		t.Fatal("issued an undo snapshot for a copy with different bytes")
	}
	// A fresh copy avoids file timestamp rounding during fixture restoration.
	request.Name = "untouched-copy"
	copyReceipt = requireUndoReceipt(t, files, request)
	if _, err := files.Undo(t.Context(), nil, copyReceipt.UndoToken); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copyReceipt.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("copied directory still exists: %v", err)
	}
}

func TestFileUndoImportSessionAndReplacedParent(t *testing.T) {
	root, outside := undoFixtureRoot(t), undoFixtureRoot(t)
	session := &Session{Context: t.Context(), Workspace: Workspace{ID: "workspace", Roots: []Root{root}}}
	other := &Session{Context: t.Context(), Workspace: session.Workspace}
	dir := filepath.Join(root.Path, "destination")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(outside.Path, "selected.txt")
	writeUndoFixture(t, path, "source")
	source, err := CaptureImportSource(path)
	if err != nil {
		t.Fatal(err)
	}
	target, err := session.CaptureImportTarget(t.Context(), ViewState{RootID: root.ID, Directory: "destination"}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	files := &Files{}
	receipt, err := files.PasteSelection(t.Context(), source, target, Copy, false)
	if err != nil || receipt.UndoToken == "" {
		t.Fatalf("paste: receipt=%+v error=%v", receipt, err)
	}
	if _, err := files.Undo(t.Context(), other, receipt.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("different session undo: %v", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := files.Undo(cancelled, session, receipt.UndoToken); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled undo: %v", err)
	}
	moved := filepath.Join(root.Path, "old-parent")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeUndoFixture(t, receipt.Path, "replacement")
	if _, err := files.Undo(t.Context(), session, receipt.UndoToken); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("replaced parent undo: %v", err)
	}
	if data, err := os.ReadFile(receipt.Path); err != nil || string(data) != "replacement" {
		t.Fatalf("undo touched replacement: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(moved, "selected.txt")); err != nil || string(data) != "source" {
		t.Fatalf("undo touched moved output: %q %v", data, err)
	}
}
