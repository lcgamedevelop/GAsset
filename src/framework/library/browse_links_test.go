package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestBrowseSymlinkRowsAndScopedActions(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := Root{ID: "fixture-root", Path: directory}
	for name, data := range map[string]string{"Target.txt": "hello", ".gitignore": "IgnoredLink\n",
		"Real folder/Deep.txt": "deep", "stale.txt": "remove these stale indexed bytes"} {
		file := filepath.Join(root.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	for link, target := range map[string]string{
		"FileLink.txt": "Target.txt", "DirectoryLink": "Real folder", "DanglingLink": "Missing.txt",
		"OutsideLink": outside, ".DotLink": "Target.txt", "IgnoredLink": "Target.txt", ".gasset-op-stage": "Target.txt",
		"Real folder/NestedLink": "Deep.txt",
	} {
		if err := os.Symlink(target, filepath.Join(root.Path, filepath.FromSlash(link))); err != nil {
			t.Skipf("symbolic links unavailable: %v", err)
		}
	}
	catalog, err := OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	session := &Session{Context: t.Context(), Catalog: catalog, Workspace: Workspace{ID: "fixture", Roots: []Root{root}}}
	stale := filepath.Join(root.Path, "stale.txt")
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Target.txt", stale); err != nil {
		t.Fatal(err)
	}
	query := Query{RootID: root.ID, Directory: ".", HideDotfiles: true}
	rows, metadata, totals, err := session.BrowseReferences(t.Context(), query, 1)
	if err != nil || len(rows) != 7 || totals != (BrowseTotals{Files: 8, Folders: 1, Bytes: 17}) {
		t.Fatalf("normal symlink browse: rows=%+v totals=%+v err=%v", rows, totals, err)
	}
	links := make(map[string]Entry)
	for _, entry := range metadata {
		if !entry.Symlink {
			continue
		}
		if entry.Directory || entry.Size != 0 || entry.Modified != 0 || entry.ID >= 0 || entry.Folder != nil {
			t.Fatalf("indexed or measured link: %+v", entry)
		}
		links[entry.Name] = entry
		if _, err := catalog.Find(t.Context(), entry.ID); err == nil {
			t.Fatalf("link present in the asset index: %+v", entry)
		}
	}
	if len(links) != 5 {
		t.Fatalf("initial metadata lacks link rows: %+v", links)
	}
	hidden, err := session.BrowsePage(t.Context(), Query{RootID: root.ID, Hidden: true})
	if err != nil || hidden.Totals != totals {
		t.Fatalf("hidden link browse: %+v (%v)", hidden, err)
	}
	dot, ignored := false, false
	for _, entry := range hidden.Entries {
		if previous, found := links[entry.Name]; found && previous.ID != entry.ID {
			t.Fatalf("hidden toggle changed path identity: %+v", entry)
		}
		dot = dot || entry.Name == ".DotLink" && entry.Symlink && entry.Hidden && !entry.Ignored
		ignored = ignored || entry.Name == "IgnoredLink" && entry.Symlink && entry.Ignored
		if entry.Name == ".gasset-op-stage" {
			t.Fatal("temporary link appeared in hidden file list")
		}
	}
	if !dot || !ignored {
		t.Fatalf("missing dot or ignored link: %+v", hidden.Entries)
	}

	filtered, err := session.BrowsePage(t.Context(), Query{RootID: root.ID, Search: "link", Offset: 1, Limit: 2})
	if err != nil || filtered.Totals != totals || filtered.Matched != 4 || len(filtered.Entries) != 2 {
		t.Fatalf("filtered and paginated links: %+v (%v)", filtered, err)
	}
	extensionQuery := Query{RootID: root.ID, Search: "link"}
	if err := extensionQuery.SetExtensionFilters([]string{".txt"}); err != nil {
		t.Fatal(err)
	}
	filtered, err = session.BrowsePage(t.Context(), extensionQuery)
	if err != nil || len(filtered.Entries) != 1 || filtered.Entries[0].Name != "FileLink.txt" {
		t.Fatalf("extension filter in the live link merge: %+v (%v)", filtered, err)
	}
	if target, err := root.ResolveBrowseLink(links["FileLink.txt"], true); err != nil || target != filepath.Join(directory, "Target.txt") {
		t.Fatalf("open in-scope target: %s (%v)", target, err)
	}
	if target, err := root.ResolveBrowseLink(links["DirectoryLink"], true); err != nil || target != filepath.Join(directory, "Real folder") {
		t.Fatalf("open in-scope directory target: %s (%v)", target, err)
	}
	for _, name := range []string{"DanglingLink", "OutsideLink"} {
		if target, err := root.ResolveBrowseLink(links[name], false); err != nil || target != filepath.Join(directory, name) {
			t.Fatalf("lexical link path %s: %s (%v)", name, target, err)
		}
		if _, err := root.ResolveBrowseLink(links[name], true); err == nil {
			t.Fatalf("opened an unbound link target: %s", name)
		}
	}
	forged := symlinkBrowseEntry(root, "DirectoryLink/NestedLink", "NestedLink", false)
	if _, err := root.ResolveBrowseLink(forged, false); err == nil {
		t.Fatal("link action followed parent symbolic link")
	}
	if _, err := session.Browse(t.Context(), Query{RootID: root.ID, Hidden: true, Directory: "DirectoryLink"}); err == nil {
		t.Fatal("Files followed linked directories")
	}
	if _, err := root.OpenRegularFile("DirectoryLink/Deep.txt"); err == nil {
		t.Fatal("regular source open followed a linked directory")
	}
	if _, err := root.OpenRegularFile("FileLink.txt"); err == nil {
		t.Fatal("regular source open followed a linked file")
	}
	if _, err := (&Files{}).Execute(t.Context(), FileRequest{
		Action: NewFolder, DestinationRoot: root, Directory: "DirectoryLink", Name: "Forbidden",
	}); err == nil {
		t.Fatal("write followed a linked directory")
	}
}

func TestStableBrowseLinkCacheRefreshesNamesAndPolicy(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "Target.txt")
	if err := os.WriteFile(target, []byte("asset"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := Root{ID: "fixture-root", Path: directory}
	catalog, err := OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	policy := DefaultGlobalIgnores()
	session := &Session{Context: t.Context(), Catalog: catalog, Workspace: Workspace{ID: "fixture", Roots: []Root{root}},
		globalIgnores: func() GlobalIgnores { return policy }}
	query := Query{RootID: root.ID, Directory: "."}
	setTime := func(offset time.Duration) {
		t.Helper()
		stamp := time.Now().Add(-offset)
		if err := os.Chtimes(directory, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	checkLink := func(want bool) {
		t.Helper()
		rows, _, totals, err := session.BrowseReferences(t.Context(), query, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := slices.ContainsFunc(rows, func(row Reference) bool { return row.Name == "NewLink" && row.Symlink })
		if found != want || (totals.Files == 2) != want {
			t.Fatalf("link visible=%v, totals=%+v, want link=%v", found, totals, want)
		}
	}
	cacheKey := [2]string{root.ID, "."}
	setTime(10 * time.Second)
	checkLink(false)
	if _, found := session.browseLinks.entries[cacheKey]; !found {
		t.Fatal("stable empty directory link list was not cached")
	}
	name := filepath.Join(directory, "NewLink")
	if err := os.Symlink("Target.txt", name); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	checkLink(true)
	if _, found := session.browseLinks.entries[cacheKey]; found {
		t.Fatal("recently changed directory reused a stale cached link list")
	}
	setTime(20 * time.Second)
	checkLink(true)
	if _, found := session.browseLinks.entries[cacheKey]; !found {
		t.Fatal("stable directory link list was not cached")
	}
	policy.Patterns = append(policy.Patterns, "NewLink")
	checkLink(false)
	policy.Patterns = policy.Patterns[:len(policy.Patterns)-1]
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("new regular file"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkLink(false)
}
