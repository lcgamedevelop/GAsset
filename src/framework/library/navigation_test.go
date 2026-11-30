package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFolderPathMaintainsMountedScope(t *testing.T) {
	catalog, root := catalogFixture(t)
	session := &Session{Context: t.Context(), Workspace: Workspace{Roots: []Root{root}}, Catalog: catalog}
	for _, input := range []string{"large/deep", filepath.Join(root.Path, "large", "deep")} {
		folder, err := session.ResolveFolder(t.Context(), root.ID, input)
		if err != nil || folder.RootID != root.ID || folder.Relative != "large/deep" {
			t.Fatalf("resolve %q: %+v, %v", input, folder, err)
		}
	}
	for _, input := range []string{"afile.bin", "large/deep/missing", t.TempDir(), "../outside"} {
		if folder, err := session.ResolveFolder(t.Context(), root.ID, input); err == nil {
			t.Fatalf("resolved unavailable or outside path %q as %+v", input, folder)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root.Path, "shortcut")); err == nil {
		if folder, err := session.ResolveFolder(t.Context(), root.ID, "shortcut"); err == nil {
			t.Fatalf("followed a mounted directory shortcut outside the workspace: %+v", folder)
		}
	}
	for _, test := range []struct{ input, want string }{
		{"L", "large"},
		{"large/d", "large/deep"},
		{filepath.Join(root.Path, "e"), "empty"},
	} {
		folders, err := session.FolderSuggestions(t.Context(), root.ID, test.input)
		if err != nil || len(folders) != 1 || folders[0].Relative != test.want {
			t.Fatalf("suggest %q: %+v, %v", test.input, folders, err)
		}
	}
	if folders, err := session.FolderSuggestions(t.Context(), root.ID, "afile"); err != nil || len(folders) != 0 {
		t.Fatalf("file appeared in folder candidates: %+v, %v", folders, err)
	}
}

func TestIndexedFileAcceptsOnlyMountedIndexedFiles(t *testing.T) {
	catalog, root := catalogFixture(t)
	canonical, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	root.Path = canonical
	session := &Session{Context: t.Context(), Workspace: Workspace{Roots: []Root{root}}, Catalog: catalog}
	entry, err := session.IndexedFile(t.Context(), filepath.Join(root.Path, "afile.bin"))
	if err != nil || entry.Directory || entry.RootID != root.ID || entry.Relative != "afile.bin" {
		t.Fatalf("resolve mounted file: %+v, %v", entry, err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"afile.bin", outside, filepath.Join(root.Path, "large")} {
		if _, err := session.IndexedFile(t.Context(), input); err == nil {
			t.Errorf("resolved invalid sample path %q", input)
		}
	}
}
