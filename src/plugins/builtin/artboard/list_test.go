package artboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func TestListCanvasesOrdersWholeWorkspaceBeforePaging(t *testing.T) {
	alpha := library.Root{ID: "alpha", Path: t.TempDir()}
	omega := library.Root{ID: "omega", Path: t.TempDir()}
	write := func(root library.Root, name string) {
		t.Helper()
		path := filepath.Join(root.Path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(editableBoard), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	for index := range 38 {
		write(omega, fmt.Sprintf("D%02d.uipreview", index))
	}
	write(alpha, "A-folder/Zulu.UIPREVIEW")
	write(omega, "same.uipreview")
	write(alpha, "same.uipreview")
	write(alpha, "Z-folder/Alpha.uipreview")
	write(omega, ".hidden.uipreview")
	write(omega, ".git/ignored.uipreview")
	write(omega, "notes.txt")
	if err := os.Mkdir(filepath.Join(alpha.Path, "directory.uipreview"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(alpha.Path, "same.uipreview"), filepath.Join(alpha.Path, "symlink.uipreview")); err != nil {
		// Windows may deny symbolic-link creation without Developer Mode.
		t.Logf("symlink fixture unavailable: %v", err)
	}
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := library.OpenSession(ctx, t.TempDir(), library.Workspace{
		ID: "canvas-fixture", Roots: []library.Root{omega, alpha},
	}, providers.Classify, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for session.Status().Running {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := session.Status().Err; err != nil {
		t.Fatal(err)
	}
	first, err := ListCanvases(ctx, session, CanvasListInput{})
	if err != nil || len(first.Items) != 40 || first.Cursor == "" ||
		first.Items[0].Path != ".hidden.uipreview" || first.Items[1].Path != "A-folder/Zulu.UIPREVIEW" ||
		first.Items[39].Path != "D37.uipreview" {
		t.Fatalf("unexpected first page: %+v, %v", first, err)
	}
	next, err := ListCanvases(ctx, session, CanvasListInput{Cursor: first.Cursor})
	if err != nil || len(next.Items) != 3 || next.Cursor != "" ||
		next.Items[0].Path != "same.uipreview" || next.Items[0].RootID != "alpha" ||
		next.Items[1].Path != "same.uipreview" || next.Items[1].RootID != "omega" ||
		next.Items[0].ResourceID == next.Items[1].ResourceID || next.Items[2].Path != "Z-folder/Alpha.uipreview" {
		t.Fatalf("unexpected second page: %+v, %v", next, err)
	}
	scoped, err := ListCanvases(ctx, session, CanvasListInput{
		RootID: alpha.ID, Directory: "A-folder", Query: " a-FOLDER ",
	})
	if err != nil || len(scoped.Items) != 1 || scoped.Items[0] != first.Items[1] {
		t.Fatalf("unexpected scoped search: %+v, %v", scoped, err)
	}
	if _, err := ListCanvases(ctx, session, CanvasListInput{RootID: "absent"}); err == nil {
		t.Fatal("canvas list accepted an unknown root")
	}
	if _, err := ListCanvases(ctx, session, CanvasListInput{Directory: "../outside"}); err == nil {
		t.Fatal("canvas list accepted an escaping directory")
	}
	if _, err := ListCanvases(ctx, session, CanvasListInput{Query: "same", Cursor: first.Cursor}); !errors.Is(err, library.ErrAssetCursorExpired) {
		t.Fatalf("canvas list did not reject a cursor for a different filter: %v", err)
	}
	t.Run("directory collection", func(t *testing.T) {
		roots, err := QueryCollection(ctx, session, CanvasListInput{})
		if err != nil || len(roots.Entries) != 0 || roots.Cursor != "" || !roots.Complete {
			t.Fatalf("root picker should provide its own rows: %+v, %v", roots, err)
		}
		root, err := QueryCollection(ctx, session, CanvasListInput{RootID: alpha.ID})
		if err != nil || len(root.Entries) != 4 || root.Cursor != "" {
			t.Fatalf("unexpected mount listing: %+v, %v", root, err)
		}
		for i, name := range []string{"A-folder", "directory.uipreview", "Z-folder", "same.uipreview"} {
			entry := root.Entries[i]
			if entry.Name != name || entry.RootID != alpha.ID || entry.Directory != (i < 3) || entry.ID <= 0 {
				t.Fatalf("unexpected row %d: %+v", i, entry)
			}
		}
		folder, err := QueryCollection(ctx, session, CanvasListInput{RootID: alpha.ID, Directory: "A-folder"})
		if err != nil || len(folder.Entries) != 0 || folder.Cursor != "" {
			t.Fatalf("direct browse must omit the alternate extension case: %+v, %v", folder, err)
		}
		folder, err = QueryCollection(ctx, session, CanvasListInput{RootID: alpha.ID, Directory: "Z-folder"})
		if err != nil || len(folder.Entries) != 1 || folder.Entries[0].Relative != "Z-folder/Alpha.uipreview" {
			t.Fatalf("unexpected direct children: %+v, %v", folder, err)
		}
		search, err := QueryCollection(ctx, session, CanvasListInput{RootID: alpha.ID, Query: " a-FOLDER "})
		if err != nil || len(search.Entries) != 1 || search.Entries[0].Relative != "A-folder/Zulu.UIPREVIEW" {
			t.Fatalf("unexpected mount search: %+v, %v", search, err)
		}
		search, err = QueryCollection(ctx, session, CanvasListInput{RootID: alpha.ID, Directory: "Z-folder", Query: "ALPHA"})
		if err != nil || len(search.Entries) != 1 || search.Entries[0].ID != folder.Entries[0].ID {
			t.Fatalf("unexpected folder search: %+v, %v", search, err)
		}
		search, err = QueryCollection(ctx, session, CanvasListInput{Query: "SAME"})
		if err != nil || len(search.Entries) != 2 || search.Entries[0].ID != root.Entries[3].ID ||
			search.Entries[1].RootID != omega.ID || search.Entries[0].ID == search.Entries[1].ID {
			t.Fatalf("unexpected workspace search: %+v, %v", search, err)
		}
		query := CanvasListInput{RootID: omega.ID}
		directFirst, err := QueryCollection(ctx, session, query)
		if err != nil || len(directFirst.Entries) != 36 || directFirst.Cursor == "" ||
			directFirst.Entries[0].Name != "D00.uipreview" || directFirst.Entries[35].Name != "D35.uipreview" {
			t.Fatalf("unexpected first folder page: %+v, %v", directFirst, err)
		}
		query.Cursor = directFirst.Cursor
		directNext, err := QueryCollection(ctx, session, query)
		if err != nil || len(directNext.Entries) != 3 || directNext.Cursor != "" ||
			directNext.Entries[0].Name != "D36.uipreview" || directNext.Entries[2].Name != "same.uipreview" {
			t.Fatalf("unexpected second folder page: %+v, %v", directNext, err)
		}
		query.RootID = alpha.ID
		if _, err := QueryCollection(ctx, session, query); !errors.Is(err, library.ErrAssetCursorExpired) {
			t.Fatalf("directory collection did not reject a cursor for another mount: %v", err)
		}
	})
	if err := session.Catalog.Scan(ctx, alpha, ".", providers.Classify); err != nil {
		t.Fatal(err)
	}
	if _, err := ListCanvases(ctx, session, CanvasListInput{Cursor: first.Cursor}); !errors.Is(err, library.ErrAssetCursorExpired) {
		t.Fatalf("canvas list did not reject an obsolete revision: %v", err)
	}
}
