package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestTreeMoveKeepsUnrelatedRowsAndDefersCollapsedChildren(t *testing.T) {
	key := func(relative string) library.MountedPathKey {
		return library.MountedPathKey{RootID: "root", Relative: relative}
	}
	pane := newFileBrowser("pane", "assets", library.ViewState{RootID: "root", Directory: ".", Mode: "Tree"})
	pane.tree.reset(key("."), []library.Reference{
		{ID: 1, Name: "Archive", Directory: true}, {ID: 2, Name: "Art", Directory: true},
		{ID: 3, Name: "Props", Directory: true},
	}, nil)
	hero := library.Entry{ID: 4, RootID: "root", Relative: "Art/hero.png", Name: "hero.png"}
	pane.tree.replaceBranch(key("Art"), []library.Reference{hero.Reference()}, []library.Entry{hero})
	pane.tree.replaceBranch(key("Props"), []library.Reference{{ID: 5, Name: "bench.obj"}, {ID: 6, Name: "lamp.obj"}}, nil)
	pane.tree.replaceBranch(key("Archive"), []library.Reference{{ID: 7, Name: "metal.obj"}}, nil)
	pane.tree.outline.Open.Add(treeItem{key: key("Art")})
	pane.tree.outline.Open.Add(treeItem{key: key("Props")})
	tester := treeViewTester(pane, 280)
	before, shown := tester.Find("hero.png")
	if !shown {
		t.Fatal("unrelated branch was not expanded")
	}
	tester.ClickAt(before.X+90, before.Y+before.H/2)
	if selected, ok := pane.tree.selectedEntry(); !ok || selected.ID != hero.ID {
		t.Fatal("could not select the unrelated entry")
	}
	generation := pane.tree.outline.Generation
	pane.tree.markDirty(library.CatalogChangeBatch{Revision: 5, Paths: []library.CatalogPathChange{
		{Path: key("Props/bench.obj"), Fields: library.CatalogMembership},
		{Path: key("Archive/bench.obj"), Fields: library.CatalogMembership},
	}}, library.SortName, false)
	demand := pane.tree.demand()
	if _, shown := demand.parents[key("Props")]; !shown {
		t.Fatal("visible source parent was not requested")
	}
	if _, shown := demand.parents[key("Archive")]; shown {
		t.Fatal("collapsed destination children were requested")
	}
	if pane.tree.branches[key("Archive")].dirty != 5 || pane.tree.outline.Generation != generation {
		t.Fatal("recording a disk change rebuilt the projection")
	}
	pane.tree.replaceBranch(key("Props"), []library.Reference{{ID: 6, Name: "lamp.obj"}}, nil)
	tester.Frame()
	if tester.HasText("bench.obj") || tester.HasText("metal.obj") {
		t.Fatal("moved file or collapsed children appeared")
	}
	if after, _ := tester.Find("hero.png"); after != before ||
		pane.tree.itemAt(pane.tree.selected).key != key(hero.Relative) ||
		!pane.tree.outline.Open.Has(treeItem{key: key("Art")}) {
		t.Fatal("patching one sibling list disturbed the unrelated selected row")
	}
	pane.tree.outline.Open.Add(treeItem{key: key("Archive")})
	tester.Frame()
	if _, shown := pane.tree.demand().parents[key("Archive")]; !shown {
		t.Fatal("opening the destination did not demand its current snapshot")
	}
	if _, ok := pane.tree.actionEntry(treeItem{key: key("Archive/metal.obj")}); ok {
		t.Fatal("a stale row was actionable before the directory read")
	}
	pane.tree.replaceBranch(key("Archive"), []library.Reference{{ID: 8, Name: "bench.obj"}, {ID: 7, Name: "metal.obj"}}, nil)
	tester.Frame()
	moved, a := tester.Find("bench.obj")
	metal, b := tester.Find("metal.obj")
	if !a || !b || moved.Y >= metal.Y || pane.tree.itemAt(pane.tree.selected).key != key(hero.Relative) {
		t.Fatal("reopened destination did not show current sorted rows and preserved selection")
	}
}

func TestTreeOffscreenBranchWaitsForScroll(t *testing.T) {
	root := library.MountedPathKey{RootID: "root", Relative: "."}
	bottom := library.MountedPathKey{RootID: "root", Relative: "z"}
	pane := newFileBrowser("pane", "assets", library.ViewState{RootID: "root", Directory: ".", Mode: "Tree"})
	var rows []library.Reference
	for i := range 50 {
		rows = append(rows, library.Reference{ID: int64(i + 1), Name: fmt.Sprintf("file-%03d", i)})
	}
	rows = append(rows, library.Reference{ID: 51, Name: "z", Directory: true})
	pane.tree.reset(root, rows, nil)
	pane.tree.replaceBranch(bottom, []library.Reference{{ID: 52, Name: "old.txt"}}, nil)
	pane.tree.outline.Open.Add(treeItem{key: bottom})
	tester := treeViewTester(pane, 180)
	before := pane.tree.outline.Generation
	pane.tree.markDirty(library.CatalogChangeBatch{Revision: 11, Paths: []library.CatalogPathChange{
		{Path: library.MountedPathKey{RootID: "root", Relative: "z/old.txt"}, Fields: library.CatalogMembership},
	}, LiveScopes: []library.MountedPathKey{bottom}}, library.SortName, false)
	if _, needed := pane.tree.demand().parents[bottom]; needed ||
		pane.tree.branches[bottom].dirty != 11 || pane.tree.outline.Generation != before {
		t.Fatal("an expanded branch below the viewport was scheduled or rebuilt")
	}
	pane.tree.outline.List.ScrollToEnd()
	tester.Frame()
	tester.Frame()
	if _, needed := pane.tree.demand().parents[bottom]; !needed {
		t.Fatal("scrolling to the offscreen branch did not demand it")
	}
	pane.tree.replaceBranch(bottom, []library.Reference{{ID: 53, Name: "current.txt"}}, nil)
	tester.Frame()
	if tester.HasText("old.txt") || !tester.HasText("current.txt") {
		t.Fatal("the new offscreen snapshot was not shown when scrolled into view")
	}
}

func TestTreeRestoresAnchorBeyondNativeLookup(t *testing.T) {
	root := library.MountedPathKey{RootID: "root", Relative: "."}
	pane := newFileBrowser("pane", "assets", library.ViewState{RootID: "root", Directory: ".", Mode: "Tree"})
	rows := make([]library.Reference, 35)
	for i := range rows {
		rows[i] = library.Reference{ID: int64(i + 1), Name: fmt.Sprintf("existing-%02d", i)}
	}
	pane.tree.reset(root, rows, nil)
	tester := treeViewTester(pane, 200)
	pane.tree.outline.List.ScrollTo(10, ui.Start)
	tester.Frame()
	first, _ := pane.tree.outline.List.Visible()
	anchor := pane.tree.itemAt(first)
	pane.tree.outline.List.Choose(first + 2)
	tester.Frame()
	selected := pane.tree.itemAt(pane.tree.selected)
	inserted := make([]library.Reference, 1_100)
	for i := range inserted {
		inserted[i] = library.Reference{ID: int64(100 + i), Name: fmt.Sprintf("added-%04d", i)}
	}
	pane.tree.replaceBranch(root, append(inserted, rows...), nil)
	tester.Frame()
	tester.Frame()
	first, _ = pane.tree.outline.List.Visible()
	if pane.tree.itemAt(first) != anchor || pane.tree.itemAt(pane.tree.selected) != selected {
		t.Fatalf("lost anchor or selection after a large key displacement: first=%d selected=%d", first, pane.tree.selected)
	}
}

func treeViewTester(pane *browser, height int) *ui.Tester {
	d := &Desktop{settings: library.Settings{Sort: library.DefaultSort()}}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		d.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 750, height)
	tester.SetLocale("en")
	return tester
}

func TestTreeRejectsQueuedNewerChangeBeforeInstallingBranch(t *testing.T) {
	root := library.MountedPathKey{RootID: "root", Relative: "."}
	group := newFilePaneGroup("assets", library.ViewState{RootID: root.RootID, Directory: ".", Mode: "Tree"})
	pane := group.first()
	pane.tree.reset(root, []library.Reference{{ID: 1, Name: "current.txt"}}, nil)
	pane.tree.generation = "session"
	session := &library.Session{Context: t.Context(), Generation: pane.tree.generation}
	ready := make(chan struct{})
	close(ready)
	open := &sessionOpen{done: ready, value: session}
	d := &Desktop{sessions: map[string]*sessionOpen{"assets": open}}
	d.treeChanges.pending = map[*sessionOpen]treeNotification{open: {
		batch: library.CatalogChangeBatch{Generation: session.Generation, Revision: 20, Paths: []library.CatalogPathChange{
			{Path: library.MountedPathKey{RootID: root.RootID, Relative: "stale.txt"}, Fields: library.CatalogMembership},
		}},
	}}
	branch := pane.tree.branches[root]
	branch.loading, branch.revision, branch.dirty = true, 10, 10
	d.finishTreeBranch(pane, branch, branchReadTicket{parent: root, session: session, revision: 10}, branchReadResult{
		rows: []library.Reference{{ID: 2, Name: "stale.txt"}},
	})
	if branch.loading || len(branch.items) != 1 || branch.items[0].key.Relative != "current.txt" || branch.dirty != 10 {
		t.Fatal("an older branch read displaced the current snapshot")
	}
}

func TestRemovedTreeDirectoryFindsClosestMountedAncestor(t *testing.T) {
	root := library.Root{ID: "root", Path: t.TempDir()}
	if err := os.Mkdir(filepath.Join(root.Path, "survives"), 0o700); err != nil {
		t.Fatal(err)
	}
	catalog, err := library.OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	session := &library.Session{Context: t.Context(), Catalog: catalog, Workspace: library.Workspace{Roots: []library.Root{root}}}
	key := library.MountedPathKey{RootID: root.ID, Relative: "survives/removed/child"}
	for _, hidden := range []bool{false, true} {
		got := missingTreeAncestor(t.Context(), session, key, hidden)
		if got.RootID != root.ID || got.Relative != "survives" {
			t.Fatalf("invalid ancestor with hidden=%t: %+v", hidden, got)
		}
	}
}

func TestTreeBootstrapRetryRequiresASettledFailedLoad(t *testing.T) {
	pane := newFileBrowser("pane", "assets", library.ViewState{RootID: "root", Directory: ".", Mode: "Tree"})
	if pane.treeNeedsBootstrap() {
		t.Fatal("an untouched pane should wait for its normal initial load")
	}
	pane.filesDirty = true
	pane.cancel = func() {}
	if pane.treeNeedsBootstrap() {
		t.Fatal("a scan should not replace an in-flight initial browse")
	}
	pane.cancel = nil
	if !pane.treeNeedsBootstrap() {
		t.Fatal("a failed initial browse should retry after a later scan")
	}
	pane.tree.reset(treeRoot(pane), nil, nil)
	pane.tree.generation = "session"
	if pane.treeNeedsBootstrap() {
		t.Fatal("an accepted tree snapshot should use branch updates")
	}
}

func TestTreeSameLengthOffscreenRenameNeedsNoRedraw(t *testing.T) {
	pane := newFileBrowser("pane", "assets", library.ViewState{RootID: "root", Directory: ".", Mode: "Tree"})
	rows := make([]library.Reference, 40)
	for i := range rows {
		rows[i] = library.Reference{ID: int64(i + 1), Name: fmt.Sprintf("file-%02d", i)}
	}
	root := treeRoot(pane)
	pane.tree.reset(root, rows, nil)
	treeViewTester(pane, 180)
	updated := slices.Clone(rows)
	updated[35] = library.Reference{ID: 100, Name: "file-35-new"}
	d := &Desktop{}
	if d.branchAffectsDisplay(pane, root, branchReadResult{rows: updated}) {
		t.Fatal("an equal-length rename below the viewport would request a frame")
	}
	moved := slices.Clone(rows)
	copy(moved[1:36], rows[:35])
	moved[0] = library.Reference{ID: 100, Name: "aaa.txt"}
	if !d.branchAffectsDisplay(pane, root, branchReadResult{rows: moved}) {
		t.Fatal("a rename that reorders a row into the viewport would skip the frame")
	}
}
