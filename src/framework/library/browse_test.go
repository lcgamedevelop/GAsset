package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenBrowseSeparatesDisplayFromIndexAndFolderTotals(t *testing.T) {
	root := Root{ID: "sample-root", Path: t.TempDir()}
	for name, content := range map[string]string{
		"assets/visible.txt": "visible", "assets/.private.txt": "private",
		"assets/skip.tmp": "ignored", "assets/.dot/inside.txt": "dot directory",
		"assets/ignored-dir/inside.txt":        "ignored directory",
		"assets/.gasset-stage/in-progress.tmp": "write in progress",
		".gitignore":                           "*.tmp\nignored-dir/\n",
	} {
		target := filepath.Join(root.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	session := &Session{Context: t.Context(), Workspace: Workspace{ID: "fixture", Roots: []Root{root}}, Catalog: catalog}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	query := Query{RootID: root.ID, Directory: "assets"}
	standard, err := session.Browse(t.Context(), query)
	if err != nil || len(standard) != 1 || standard[0].Name != "visible.txt" {
		t.Fatalf("standard display: %+v (%v)", standard, err)
	}
	wantTotals := BrowseTotals{Files: 2, Folders: 1, Bytes: int64(len("visible") + len("private"))}
	filtered := query
	filtered.Search = "visible"
	filtered.Limit = 1
	page, err := session.BrowsePage(t.Context(), filtered)
	if err != nil || page.Matched != 1 || len(page.Entries) != 1 || page.Totals != wantTotals {
		t.Fatalf("ordinary browse footer changed with the search: %+v (%v)", page, err)
	}
	filtered = query
	filtered.Hidden, filtered.KeepFolders = true, true
	filtered.Types = []string{"extension:.nonmatching"}
	filtered.Limit, filtered.Offset = 1, 1
	page, err = session.BrowsePage(t.Context(), filtered)
	if err != nil || page.Matched != 2 || page.Totals != wantTotals ||
		len(page.Entries) != 1 || !page.Entries[0].Directory || !page.Entries[0].Ignored {
		t.Fatalf("hidden browse lost independent totals, matched counts, or folders: %+v (%v)", page, err)
	}
	filtered.Hidden, filtered.Offset = false, 0
	filtered.Directory = "."
	page, err = session.BrowsePage(t.Context(), filtered)
	if err != nil || page.Matched != 1 || len(page.Entries) != 1 || page.Entries[0].Name != "assets" {
		t.Fatalf("type filtering excluded the visible folder: %+v (%v)", page, err)
	}
	query.Hidden = true
	entries, err := session.Browse(t.Context(), query)
	if err != nil || len(entries) != 5 {
		t.Fatalf("full display: %+v (%v)", entries, err)
	}
	byName := make(map[string]Entry)
	for _, entry := range entries {
		byName[entry.Name] = entry
	}
	if row := byName[".private.txt"]; !row.Hidden || row.Ignored || row.ID <= 0 {
		t.Fatalf("nonignored dotfile: %+v", row)
	}
	if row := byName["visible.txt"]; row.ID != standard[0].ID {
		t.Fatalf("indexed identity changed across the display toggle: %+v", row)
	}
	skipped := byName["skip.tmp"]
	if !skipped.Ignored || skipped.Hidden || skipped.ID >= 0 || skipped.Size != int64(len("ignored")) || skipped.RootID != root.ID || skipped.Relative != "assets/skip.tmp" {
		t.Fatalf("ignored file identity and display metadata: %+v", skipped)
	}
	if info, err := os.Stat(filepath.Join(root.Path, "assets", "skip.tmp")); err != nil || skipped.Modified != info.ModTime().UnixNano() {
		t.Fatalf("ignored file modified time is invalid: %+v (%v)", skipped, err)
	}
	query.Search = "skip"
	exact, err := session.Browse(t.Context(), query)
	if err != nil || len(exact) != 1 || exact[0].Reference() != skipped.Reference() {
		t.Fatalf("ignored browse path is unstable: %+v (%v)", exact, err)
	}
	if _, err := session.Catalog.Find(t.Context(), skipped.ID); err == nil {
		t.Fatal("ignored path was published to the index")
	}
	folder, err := session.Catalog.List(t.Context(), Query{RootID: root.ID, Search: "assets"})
	if err != nil || len(folder) != 1 || folder[0].Folder.Files != 3 ||
		folder[0].Folder.Bytes != int64(len("visible")+len("private")+len("dot directory")) {
		t.Fatalf("index totals changed: %+v (%v)", folder, err)
	}
	for _, name := range []string{"assets/ignored-dir", "assets/.dot"} {
		if _, err := session.ResolveBrowseFolder(t.Context(), root.ID, name, false); !errors.Is(err, ErrBrowseHiddenFolder) {
			t.Fatalf("hidden folder resolved in regular mode: %s (%v)", name, err)
		}
		if got, err := session.ResolveBrowseFolder(t.Context(), root.ID, name, true); err != nil || got.Relative != name {
			t.Fatalf("could not navigate to %s: %+v (%v)", name, got, err)
		}
	}
	descendants, err := session.Browse(t.Context(), Query{RootID: root.ID, Directory: "assets/ignored-dir", Hidden: true})
	if err != nil || len(descendants) != 1 || !descendants[0].Ignored || descendants[0].ID >= 0 {
		t.Fatalf("ignored parent did not apply to contents: %+v (%v)", descendants, err)
	}
	suggestions, err := session.BrowseFolderSuggestions(t.Context(), root.ID, "assets/ign", true)
	if err != nil || len(suggestions) != 1 || suggestions[0].Relative != "assets/ignored-dir" {
		t.Fatalf("hidden folder completion failed: %+v (%v)", suggestions, err)
	}
	for _, name := range []string{"../outside", "assets/.gasset-stage"} {
		if _, err := session.Browse(t.Context(), Query{RootID: root.ID, Directory: name, Hidden: true}); err == nil {
			t.Fatalf("hidden browse exposed a reserved directory: %s", name)
		}
	}
}
