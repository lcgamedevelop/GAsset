package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGlobalIgnoresPersistAndRejectStaleWrites(t *testing.T) {
	state := t.TempDir()
	store, err := OpenGlobalIgnoreStore(state)
	if err != nil {
		t.Fatal(err)
	}
	next := store.Snapshot()
	if next.Revision != "0" || !next.UseGitIgnore || !slices.Equal(next.Patterns, []string{".git/", ".gasset/"}) {
		t.Fatalf("unexpected defaults: %+v", next)
	}
	next.Revision = NextIgnoreRevision(next.Revision)
	next.UseGitIgnore = false
	next.Patterns = []string{"*.tmp", "!keep.tmp"}
	if err := store.Replace(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	next.Patterns[0] = "conflicting"
	if err := store.Replace(t.Context(), next); err == nil {
		t.Fatal("stale revision replaced global rules")
	}
	reopened, err := OpenGlobalIgnoreStore(state)
	if err != nil {
		t.Fatal(err)
	}
	saved := reopened.Snapshot()
	if saved.Revision != "1" || saved.UseGitIgnore || !slices.Equal(saved.Patterns, []string{"*.tmp", "!keep.tmp"}) {
		t.Fatalf("unexpected saved policy: %+v", saved)
	}
}

func TestIgnorePolicyControlsCatalogAndFolderTotals(t *testing.T) {
	catalog, root := catalogFixture(t)
	fixtures := map[string]string{
		".gitignore": "top.skip\nignored/\n!ignored/a.bin\n",
		"top.skip":   "skip", "ignored/a.bin": "hidden", ".git/asset.bin": "internal",
		"small/.gitignore": "nested.tmp\n", "small/nested.tmp": "git",
		"small/exact[.bin": "exact", "small/keep.tmp": "keep", "small/lose.tmp": "lose",
		"small/deep/drop-a.bin": "globstar", "small/deep/keep-b.bin": "other",
	}
	for name, content := range fixtures {
		full := filepath.Join(root.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	global := DefaultGlobalIgnores()
	global.Patterns = append(global.Patterns, "*.tmp", "!exact*.bin")
	workspace := WorkspaceIgnores{
		Patterns: []IgnorePattern{
			{Pattern: "!small/keep.tmp"},
			{RootID: root.ID, Directory: "small", Pattern: "**/drop-?.bin"},
			{RootID: "other-root", Directory: "small", Pattern: "keep*"},
		},
		Paths: []IgnorePath{{RootID: root.ID, Path: "small/exact[.bin"}},
	}
	check := func(directory string, want []string) {
		t.Helper()
		entries, err := catalog.List(t.Context(), Query{RootID: root.ID, Directory: directory})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name)
			if entry.Name == "small" && entry.Folder.Bytes != 3+int64(len(fixtures["small/.gitignore"]))+4+5 {
				t.Fatalf("indexed size includes ignored entries: %+v", entry.Folder)
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Fatalf("contents of %s = %v, want %v", directory, names, want)
		}
	}
	if err := catalog.scanWithIgnores(t.Context(), root, ".", nil, global, workspace, nil); err != nil {
		t.Fatal(err)
	}
	check(".", []string{".gitignore", "afile.bin", "empty", "large", "small"})
	check("small", []string{".gitignore", "asset.bin", "deep", "keep.tmp"})
	check("small/deep", []string{"keep-b.bin"})
	if err := os.WriteFile(filepath.Join(root.Path, ".gitignore"), []byte(strings.Join([]string{"large/", "!large/deep/asset.bin"}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := catalog.scanWithIgnores(t.Context(), root, "large/deep", nil, global, workspace, nil); err != nil {
		t.Fatal(err)
	}
	check("large/deep", nil)
	global.UseGitIgnore = false
	if err := catalog.scanWithIgnores(t.Context(), root, ".", nil, global, workspace, nil); err != nil {
		t.Fatal(err)
	}
	check(".", []string{".gitignore", "afile.bin", "empty", "ignored", "large", "small", "top.skip"})
	check("large/deep", []string{"asset.bin"})
}
