package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUndoTreeCapturePreservesDepthFirstOrder(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll("tree/a/empty", 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tree/a/z", "tree/a-", "tree/界"} {
		if err := root.WriteFile(name, []byte(name), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	items, err := captureUndoItems(t.Context(), root, "tree")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, item := range items {
		paths = append(paths, item.relative)
	}
	if want := []string{".", "a", "a/empty", "a/z", "a-", "界"}; !slices.Equal(paths, want) {
		t.Fatalf("captured order %q, want %q", paths, want)
	}
}

func TestUndoTreeCaptureUsesOpenedDirectoryMetadata(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("tree", 0o750); err != nil {
		t.Fatal(err)
	}
	listed, err := root.Lstat("tree")
	if err != nil {
		t.Fatal(err)
	}
	stamp := listed.ModTime().Add(-time.Hour).Truncate(time.Second)
	if err := root.Chtimes("tree", stamp, stamp); err != nil {
		t.Fatal(err)
	}
	var captured time.Time
	err = walkUndoDirectory(t.Context(), root, "tree", listed, func(_ *os.Root, _, _ string, observed fs.FileInfo) error {
		captured = observed.ModTime()
		return nil
	})
	if err != nil || !captured.Equal(stamp) {
		t.Fatalf("captured directory modification time %v, want %v: %v", captured, stamp, err)
	}
}

func TestUndoTreeCaptureRejectsRenamedParent(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("parent", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("parent/member", []byte("saved"), 0o640); err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat(".")
	if err != nil {
		t.Fatal(err)
	}
	var items []undoItem
	visit := func(directory *os.Root, relative, name string, observed fs.FileInfo) error {
		items = append(items, undoItem{relative: relative, info: observed})
		if relative != "parent/member" {
			return nil
		}
		if err := root.Rename("parent", "retained"); err != nil {
			t.Fatal(err)
		}
		if err := root.Mkdir("parent", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile("parent/member", []byte("edits"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := root.Chtimes("parent/member", observed.ModTime(), observed.ModTime()); err != nil {
			t.Fatal(err)
		}
		if body, err := directory.ReadFile(name); err != nil || string(body) != "saved" {
			t.Fatalf("original directory handle read %q: %v", body, err)
		}
		return nil
	}
	if err := walkUndoDirectory(t.Context(), root, ".", info, visit); err != nil {
		t.Fatal(err)
	}
	// Check the descendants directly so the changed root metadata cannot
	// make this test pass before resolving the replaced live parent path.
	if err := checkUndoTree(t.Context(), root, items[1:]); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("accepted an exchanged directory at the original name: %v", err)
	}
	if body, err := root.ReadFile("parent/member"); err != nil || string(body) != "edits" {
		t.Fatalf("live replacement read %q: %v", body, err)
	}
}

func TestUndoTreeCaptureRetainsDepthLimit(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	deepest := "tree/" + strings.Repeat("d/", transferTreeMaxDepth-2) + "d"
	if err := root.MkdirAll(filepath.FromSlash(deepest), 0o750); err != nil {
		t.Fatal(err)
	}
	items, err := captureUndoItems(t.Context(), root, "tree")
	if err != nil || len(items) != transferTreeMaxDepth {
		t.Fatalf("maximum supported tree: %d items, %v", len(items), err)
	}
	if err := root.Mkdir(filepath.FromSlash(deepest+"/d"), 0o750); err != nil {
		t.Fatal(err)
	}
	if items, err := captureUndoItems(t.Context(), root, "tree"); err == nil || len(items) != 0 {
		t.Fatalf("captured the tree beyond the depth budget: %d items, %v", len(items), err)
	}
}
