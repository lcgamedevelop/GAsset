package diagramview

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestDiagramCollectionFolderSearchAndRevisions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first := library.Root{ID: "root-a", Path: t.TempDir()}
	second := library.Root{ID: "root-b", Path: t.TempDir()}
	const class = "classDiagram\r\nclass First\r\n"
	const otherClass = "---\r\ntitle: Révision\r\n---\r\nclassDiagram\r\nclass Later\r\n"
	const mind = "mindmap\r\n  root((Board))\r\n"
	const mixed = "intro\r\n```mermaid\r\n" + class + "```\r\n```mermaid\r\n" + otherClass + "```\r\n```mermaid\r\n" + mind + "```\r\n"
	write := func(root library.Root, name, body string) {
		t.Helper()
		filename := filepath.Join(root.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(first, "folder/Mixed.MD", mixed)
	write(first, "folder/nested/Ancestor.mmd", "\ufeff"+class)
	write(first, "folder-copy/Wrong scope.mermaid", class)
	write(first, "folder/Notes.md", "plain document")
	write(first, "folder/Ignore.md", mixed)
	write(first, ".gitignore", "folder/Ignore.md\n")
	write(second, "folder/Extra.md", mixed)
	for index := 0; index < 40; index++ {
		write(first, fmt.Sprintf("large/Comment %02d.md", index), "plain document")
	}
	write(first, "large/Z Diagram.mermaid", class)
	if err := os.Symlink(filepath.Join(second.Path, "folder", "Extra.md"), filepath.Join(first.Path, "folder", "Link.md")); err != nil {
		t.Logf("the optional symbolic link fixture is unavailable: %v", err)
	}
	session := indexedDiagramFixture(t, ctx, library.UnregisteredType, first, second)
	query := func(kind string, args CollectionQuery) CollectionPage {
		t.Helper()
		page, err := QueryCollection(ctx, session, kind, args)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	paths := func(page CollectionPage) []string {
		var result []string
		for _, item := range page.Items {
			result = append(result, item.Entry.Relative)
		}
		return result
	}
	args := CollectionQuery{RootID: first.ID, Directory: "folder"}
	browse := query("class", args)
	if !slices.Equal(paths(browse), []string{"folder/nested", "folder/Mixed.MD"}) || browse.Items[1].MatchCount != 2 {
		t.Fatalf("direct browse = %#v", browse)
	}
	if page := query("mindmap", args); !slices.Equal(paths(page), paths(browse)) || page.Items[1].MatchCount != 1 || page.Items[1].Line != 14 {
		t.Fatalf("mind map browse = %#v", page)
	}
	args.Query = "RÉVISION"
	title := query("class", args)
	if len(title.Items) != 1 || title.Items[0].Title != "Révision" || title.Items[0].Locator == browse.Items[1].Locator {
		t.Fatalf("case-insensitive title search = %#v", title)
	}
	args.Query = "FOLDER"
	recursive := query("class", args)
	if !slices.Equal(paths(recursive), []string{"folder/nested/Ancestor.mmd", "folder/Mixed.MD", "folder/Mixed.MD"}) ||
		!strings.HasPrefix(recursive.Items[0].Locator.BlockID, "document:3:") {
		t.Fatalf("scoped recursive path search = %#v", recursive)
	}
	standalone := recursive.Items[0]
	source, err := documents.ReadDiagramSource(ctx, first, standalone.Entry, "class", standalone.Locator.FileRevision)
	if err != nil || len(source.Blocks) != 1 || source.Blocks[0].ID != standalone.Locator.BlockID || source.Blocks[0].Body != class {
		t.Fatalf("standalone locator = %#v, %v", source, err)
	}
	args.Query, args.Limit = "mixed", 1
	firstPage := query("class", args)
	if len(firstPage.Items) != 1 || firstPage.Cursor == "" || firstPage.Items[0].MatchCount != 2 {
		t.Fatalf("first page of two blocks = %#v", firstPage)
	}
	args.Cursor = firstPage.Cursor
	secondPage := query("class", args)
	if len(secondPage.Items) != 1 || secondPage.Items[0].Locator != title.Items[0].Locator || secondPage.Cursor != "" {
		t.Fatalf("continuation resumed wrong block = %#v", secondPage)
	}
	if _, err := QueryCollection(ctx, session, "mindmap", args); err == nil {
		t.Fatal("a cursor was accepted by the other kind")
	}
	write(first, "folder/Mixed.MD", strings.Replace(mixed, "Later", "Other", 1))
	if _, err := QueryCollection(ctx, session, "class", args); !errors.Is(err, ErrCollectionChanged) || !errors.Is(err, library.ErrSourceRevision) {
		t.Fatalf("a partial-file cursor accepted an edited source: %v", err)
	}
	largeArgs := CollectionQuery{RootID: first.ID, Directory: "large", Query: "diagram"}
	page := query("class", largeArgs)
	if len(page.Items) != 0 || page.Cursor == "" {
		t.Fatalf("candidate budget did not return a continuation: %#v", page)
	}
	largeArgs.Cursor = page.Cursor
	page = query("class", largeArgs)
	if !slices.Equal(paths(page), []string{"large/Z Diagram.mermaid"}) || page.Cursor != "" {
		t.Fatalf("empty continuation skipped a candidate: %#v", page)
	}
	if err := session.Catalog.Invalidate(ctx, first.ID, "large"); err != nil {
		t.Fatal(err)
	}
	if _, err := QueryCollection(ctx, session, "class", largeArgs); !errors.Is(err, ErrCollectionChanged) {
		t.Fatalf("a cursor was accepted after its catalog revision changed: %v", err)
	}
}

func indexedDiagramFixture(t *testing.T, ctx context.Context, classify library.Classifier, roots ...library.Root) *library.Session {
	t.Helper()
	catalog, err := library.OpenCatalog(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = catalog.Close() })
	for _, root := range roots {
		if err := catalog.Scan(ctx, root, ".", classify); err != nil {
			t.Fatal(err)
		}
	}
	return &library.Session{Workspace: library.Workspace{ID: "diagram-fixture", Roots: roots},
		Catalog: catalog, Context: ctx, Generation: rand.Text()}
}
