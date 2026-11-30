package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceMountChangesPreserveRegistrationAndRejectStaleScope(t *testing.T) {
	state := t.TempDir()
	store, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	original, err := store.Add("Work", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	first := original.Roots[0]
	if err := os.WriteFile(filepath.Join(first.Path, "preserve.txt"), []byte("preserved"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveView(original.ID, ViewState{RootID: first.ID, Directory: "before", Mode: "Grid"}); err != nil {
		t.Fatal(err)
	}
	secondPath := t.TempDir()
	apply := func(expected Workspace, request MountChange) MountReceipt {
		t.Helper()
		value, err := store.ChangeMount(t.Context(), expected, request)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	second := apply(original, MountChange{Path: secondPath, Select: true})
	if !second.Changed || second.RootID == first.ID {
		t.Fatalf("unexpected mount receipt: %+v", second)
	}
	if _, err := store.ChangeMount(t.Context(), original, MountChange{RootID: first.ID}); err == nil {
		t.Fatal("stale mount snapshot accepted")
	}
	active, _ := store.Lookup(original.ID)
	if _, err := store.ChangeMount(t.Context(), active, MountChange{RootID: first.ID, Path: secondPath}); err == nil {
		t.Fatal("rebinding to another mount accepted")
	}
	if duplicate := apply(active, MountChange{Path: secondPath}); duplicate.Changed || duplicate.RootID != second.RootID {
		t.Fatalf("duplicate mount changed the workspace: %+v", duplicate)
	}
	if unmount := apply(active, MountChange{RootID: second.RootID}); !unmount.Changed {
		t.Fatal("unmount made no change")
	}
	after, _ := store.Lookup(original.ID)
	if len(after.Roots) != 1 || len(after.DetachedRoots) != 1 || after.DetachedRoots[0].ID != second.RootID {
		t.Fatalf("unmount did not retain registration: %+v", after)
	}
	if view := store.Snapshot().Views[original.ID]; view.RootID != first.ID || view.Directory != "." || view.Mode != "Grid" {
		t.Fatalf("unmount did not persist the fallback view: %+v", view)
	}
	if rebinding := apply(after, MountChange{RootID: second.RootID, Path: t.TempDir()}); rebinding.RootID != second.RootID || !rebinding.Changed {
		t.Fatalf("rebind did not keep root identity: %+v", rebinding)
	}
	reopened, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	active, _ = reopened.Lookup(original.ID)
	if len(active.Roots) != 2 || len(active.DetachedRoots) != 0 || active.Roots[1].ID != second.RootID {
		t.Fatalf("root bindings did not persist: %+v", active)
	}
	if active.Roots[1].Label() != after.DetachedRoots[0].Name {
		t.Fatalf("rebind changed the registered name to %q", active.Roots[1].Label())
	}
	if body, err := os.ReadFile(filepath.Join(first.Path, "preserve.txt")); err != nil || string(body) != "preserved" {
		t.Fatalf("unmount changed the source file: %q (%v)", body, err)
	}
}

func TestCatalogMountScopeHidesDetachedAndReboundEntriesUntilPublication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	ctx := t.Context()
	oldRoot := Root{ID: "mounted", Path: t.TempDir()}
	newRoot := Root{ID: oldRoot.ID, Path: t.TempDir()}
	for _, fixture := range []struct{ root, file string }{
		{root: oldRoot.Path, file: "retired.txt"},
		{root: oldRoot.Path, file: "same.txt"},
		{root: newRoot.Path, file: "same.txt"},
		{root: newRoot.Path, file: "mounted.txt"},
	} {
		if err := os.WriteFile(filepath.Join(fixture.root, fixture.file), []byte(fixture.file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open := func(roots ...Root) *Catalog {
		t.Helper()
		catalog, err := OpenCatalog(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := catalog.configureMounts(ctx, roots); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close() })
		return catalog
	}
	lookup := func(catalog *Catalog, name string) Entry {
		t.Helper()
		entries, err := catalog.List(ctx, Query{Search: name})
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected %q, got %v (%v)", name, entries, err)
		}
		return entries[0]
	}
	first := open(oldRoot)
	if err := first.Scan(ctx, oldRoot, ".", nil); err != nil {
		t.Fatal(err)
	}
	common := lookup(first, "same.txt")
	retired := lookup(first, "retired.txt")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	detached := open()
	if entries, err := detached.Ordered(ctx, Query{}); err != nil || len(entries) != 0 {
		t.Fatalf("detached catalog exposes old rows: %v (%v)", entries, err)
	}
	if _, err := detached.Find(ctx, retired.ID); err == nil {
		t.Fatal("detached catalog exposed a direct ID")
	}
	if err := detached.Close(); err != nil {
		t.Fatal(err)
	}
	rebound := open(newRoot)
	if page, err := rebound.ListPage(ctx, Query{RootID: newRoot.ID}, ""); err != nil || page.Complete || len(page.Entries) != 0 {
		t.Fatalf("rebound index published stale data: %+v (%v)", page, err)
	}
	if err := rebound.Scan(ctx, newRoot, ".", nil); err != nil {
		t.Fatal(err)
	}
	if same := lookup(rebound, "same.txt"); same.ID != common.ID {
		t.Fatalf("rebind changed common resource ID from %d to %d", common.ID, same.ID)
	}
	if _, err := rebound.Find(ctx, retired.ID); err == nil {
		t.Fatal("rebind exposed a removed source row")
	}
	_ = lookup(rebound, "mounted.txt")
}
