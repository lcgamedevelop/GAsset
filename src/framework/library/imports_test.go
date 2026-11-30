package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestImportIntoIndexedDropTarget(t *testing.T) {
	catalog, root := catalogFixture(t)
	path, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	root.Path = path
	session := &Session{Context: t.Context(), Catalog: catalog, Workspace: Workspace{Roots: []Root{root}}}
	entries, err := catalog.List(t.Context(), Query{RootID: root.ID, Directory: ".", Sort: DefaultSort()})
	if err != nil {
		t.Fatal(err)
	}
	var row Entry
	for _, entry := range entries {
		if entry.Name == "empty" {
			row = entry
			break
		}
	}
	if row.ID == 0 {
		t.Fatal("expected an indexed directory")
	}
	target, err := session.CaptureImportTarget(t.Context(),
		ViewState{RootID: root.ID, Directory: "."}, Entry{ID: row.ID, Directory: true})
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	incoming := filepath.Join(outside, "incoming")
	for _, dir := range []string{"assets", "empty child"} {
		if err := os.MkdirAll(filepath.Join(incoming, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	want := "source payload"
	incomingFile := filepath.Join(incoming, "assets", "plan.txt")
	if err := os.WriteFile(incomingFile, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := CaptureImportSource(incoming + string(filepath.Separator))
	if err != nil {
		t.Fatal(err)
	}
	files := &Files{}
	receipt, err := files.Import(t.Context(), source, target, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root.Path, "empty", "incoming"); receipt.Path != want || receipt.Action != Copy {
		t.Fatalf("unexpected receipt %#v, want copy to %s", receipt, want)
	}
	for _, path := range []string{incomingFile, filepath.Join(receipt.Path, "assets", "plan.txt")} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("%s: got %q, %v", path, data, err)
		}
	}
	if info, err := os.Stat(filepath.Join(receipt.Path, "empty child")); err != nil || !info.IsDir() {
		t.Fatalf("missing copied empty directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root.Path, "incoming")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drop wrote to the pane directory instead of the row: %v", err)
	}
	if _, err := files.Import(t.Context(), source, target, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	duplicate, err := files.Import(t.Context(), source, target, true)
	if err != nil || duplicate.Path != filepath.Join(root.Path, "empty", "incoming (2)") {
		t.Fatalf("keep both receipt %#v, %v", duplicate, err)
	}
}

func TestImportRejectsReplacedSelections(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	mount := Root{ID: "root", Path: root}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session := &Session{Context: ctx, Workspace: Workspace{Roots: []Root{mount}}}
	path := filepath.Join(outside, "plan.txt")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := CaptureImportSource(path)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "target")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	target, err := session.CaptureImportTarget(t.Context(), ViewState{RootID: mount.ID, Directory: "target"}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(directory, directory+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	files := &Files{}
	if _, err := files.Import(t.Context(), source, target, false); err == nil {
		t.Fatal("accepted a replacement destination directory")
	}
	target, err = session.CaptureImportTarget(t.Context(), ViewState{RootID: mount.ID, Directory: "target"}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Import(t.Context(), source, target, false); err == nil {
		t.Fatal("accepted a replacement selected source file")
	}
	cancel()
	if _, err := files.Import(t.Context(), source, target, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed session accepted import or lost cancellation: %v", err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed imports left files in destination: %v, %v", entries, err)
	}
}

func TestIndexedDragMoveCopyAndScope(t *testing.T) {
	catalog, root := catalogFixture(t)
	var err error
	root.Path, err = filepath.EvalSymlinks(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	// Give the directory a stable revision before indexing it on Windows.
	folderTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(filepath.Join(root.Path, "large"), folderTime, folderTime); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	session := &Session{Context: t.Context(), Catalog: catalog, Workspace: Workspace{Roots: []Root{root}}}
	entries, err := catalog.List(t.Context(), Query{RootID: root.ID, Directory: ".", Sort: DefaultSort()})
	if err != nil {
		t.Fatal(err)
	}
	var file, folder Entry
	for _, entry := range entries {
		switch entry.Name {
		case "afile.bin":
			file = entry
		case "large":
			folder = entry
		}
	}
	if file.ID == 0 || folder.ID == 0 {
		t.Fatal("missing drag fixtures")
	}
	src, err := session.CaptureIndexedImportSource(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	targetAt := func(s *Session, rel string) ImportTarget {
		t.Helper()
		target, err := s.CaptureImportTarget(t.Context(), ViewState{RootID: root.ID, Directory: rel}, Entry{})
		if err != nil {
			t.Fatal(err)
		}
		return target
	}
	files := &Files{}
	if receipt, err := files.TransferSelection(t.Context(), src, targetAt(session, "."), Move, true); err != nil || receipt.Path != "" {
		t.Fatalf("same-directory drop = %#v, %v", receipt, err)
	}
	if _, err := files.PasteSelection(t.Context(), src, targetAt(session, "."), Copy, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("same-directory paste = %v, want conflict", err)
	}
	copyInPlace, err := files.PasteSelection(t.Context(), src, targetAt(session, "."), Copy, true)
	if err != nil || copyInPlace.Path != filepath.Join(root.Path, "afile (2).bin") {
		t.Fatalf("keep both paste in original directory = %#v, %v", copyInPlace, err)
	}
	foreign := &Session{Context: t.Context(), Workspace: session.Workspace}
	foreignTarget := targetAt(foreign, "empty")
	if _, err := files.TransferSelection(t.Context(), src, foreignTarget, Move, false); err == nil {
		t.Fatal("foreign session accepted move")
	}
	if _, err := files.TransferSelection(t.Context(), src, foreignTarget, Copy, false); err != nil {
		t.Fatal(err)
	}
	inPlace := targetAt(session, "empty")
	if _, err := files.TransferSelection(t.Context(), src, inPlace, Move, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("same-name move = %v, want conflict", err)
	}
	duplicate, err := files.TransferSelection(t.Context(), src, inPlace, Move, true)
	if err != nil || duplicate.Path != filepath.Join(root.Path, "empty", "afile (2).bin") || duplicate.Action != Move {
		t.Fatalf("keep both move = %#v, %v", duplicate, err)
	}
	if _, err := os.Stat(filepath.Join(root.Path, "afile.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source remains after move: %v", err)
	}
	folderSource, err := session.CaptureIndexedImportSource(t.Context(), folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.TransferSelection(t.Context(), folderSource, targetAt(session, "large/deep"), Move, false); err == nil {
		t.Fatal("accepted a descendant drop")
	}
	moved, err := files.TransferSelection(t.Context(), folderSource, inPlace, Move, false)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(moved.Path, "deep", "asset.bin")); err != nil || info.Size() != 30 {
		t.Fatalf("missing copied descendant: %v", err)
	}
}
