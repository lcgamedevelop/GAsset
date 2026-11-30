package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestExactExtensionFiltersInIndexedAndLiveFolders(t *testing.T) {
	ctx := t.Context()
	root := Root{ID: "test-root", Path: t.TempDir()}
	if err := os.Mkdir(filepath.Join(root.Path, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"lower.png": "a", "upper.PNG": "b", "README": "readme", "bundle.TAR.GZ": "bundle",
		"child/nested.PNG": "child", ".hidden.png": "hidden", "ignore.tmp": "ignored", ".gitignore": "*.tmp\n",
	} {
		if err := os.WriteFile(filepath.Join(root.Path, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := OpenCatalog(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if err := catalog.Scan(ctx, root, ".", nil); err != nil {
		t.Fatal(err)
	}
	session := &Session{Context: ctx, Catalog: catalog, Workspace: Workspace{ID: "test", Roots: []Root{root}}}
	for _, check := range []struct {
		directory  string
		extensions []string
		hidden     bool
		want       []string
	}{
		{".", []string{".png"}, false, []string{"child", "lower.png"}},
		{".", []string{".PNG", ""}, false, []string{"README", "child", "upper.PNG"}},
		{".", []string{".TAR.GZ"}, false, []string{"bundle.TAR.GZ", "child"}},
		{"child", []string{".PNG"}, false, []string{"nested.PNG"}},
		{".", []string{".png", ".tmp"}, true, []string{".hidden.png", "child", "ignore.tmp", "lower.png"}},
		{".", []string{""}, true, []string{"README", "child"}},
	} {
		query := Query{RootID: root.ID, Directory: check.directory, KeepFolders: true, Hidden: check.hidden}
		if err := query.SetExtensionFilters(check.extensions); err != nil {
			t.Fatal(err)
		}
		page, err := session.BrowsePage(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range page.Entries {
			names = append(names, entry.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, check.want) || page.Matched != int64(len(check.want)) {
			t.Errorf("extension query %+v returned %v, want %v", query, names, check.want)
		}
	}
	options, err := catalog.FileExtensions(ctx, Query{Roots: []string{root.ID}}, []string{".tar.gz"}, "", nil)
	if err != nil || !options.Complete || options.Limited ||
		!slices.Contains(options.Values, ".TAR.GZ") || !slices.Contains(options.Values, ".PNG") ||
		!slices.Contains(options.Values, "") || slices.Contains(options.Values, ".tmp") {
		t.Fatalf("extension discovery: %+v (%v)", options, err)
	}
}
