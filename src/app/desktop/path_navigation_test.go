package desktop

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestFilesPathKeyboardInPane(t *testing.T) {
	root := library.Root{ID: "root", Path: t.TempDir()}
	place := library.ViewState{RootID: root.ID, Directory: ".", Mode: "Details"}
	group := newFilePaneGroup("files", place)
	pane := group.first()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	close(ready)
	desktop := &Desktop{
		settings:  library.Settings{Active: "files"},
		filePanes: map[string]*filePaneGroup{"files": group},
		sessions: map[string]*sessionOpen{"files": {done: ready, value: &library.Session{
			Context: ctx, Workspace: library.Workspace{Roots: []library.Root{root}},
		}}},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			desktop.toolbarPath(c, pane, explorerToolbarFull, 720)
			desktop.pathSuggestions(c, pane)
			ui.Button(c, "Next control")
		})
	}, 720, 250)
	tester.SetLocale("en")
	tester.Key(ui.Cmd, ui.KeyL)
	if !tester.Focused("Enter path") || pane.pathNav.draft != root.Path {
		t.Fatalf("Edit path did not focus the inline path, draft = %q", pane.pathNav.draft)
	}
	tester.Key(0, ui.KeyEscape)
	bar, found := tester.Find("Edit path")
	if !found || pane.pathNav.editing {
		t.Fatal("the path bar did not return after cancelling")
	}
	tester.ClickAt(bar.X+bar.W-12, bar.Y+bar.H/2)
	tester.ClickAt(bar.X+bar.W-12, bar.Y+bar.H/2)
	if !tester.Focused("Enter path") {
		t.Fatal("double-click did not focus the inline path")
	}
	// Exercise Tab with a completed async request represented by its published candidate.
	// Cancel the fake session so this test does not need a desktop window or catalog.
	cancel()
	desktop.pluginUI.settings.values.PathCompletion = true
	completed := filepath.Join(root.Path, "Child")
	pane.pathNav.suggestions = []library.MountedFolder{{Path: completed}}
	tester.Frame()
	if !tester.HasText("Matching folders") {
		t.Fatal("expected inline folder candidates")
	}
	tester.Key(0, ui.KeyTab)
	if pane.pathNav.draft != completed || !tester.Focused("Enter path") || pane.place != place {
		t.Fatalf("Tab changed focus or navigated instead of completing the draft: %q", pane.pathNav.draft)
	}
	tester.Key(0, ui.KeyEscape)
	if pane.pathNav.editing || tester.HasText("Matching folders") || pane.place != place {
		t.Fatal("Escape did not restore the original folder")
	}
}

func TestFilesPathCrumbsScrollAtMinimumWidth(t *testing.T) {
	parts := []string{"Project", "First long directory", "Second long directory", "Leaf"}
	chosen := -1
	var query string
	var toolbar explorerToolbarState
	tester := ui.NewTester(func(c *ui.Context) {
		width, _ := c.Size()
		explorerToolbar(c, &toolbar, width, explorerToolbarOptions{
			Search: &query,
			Path: func(c *ui.Context, mode explorerToolbarLayout) {
				filePathCrumbs(c, parts, pathCrumbLayout{browsePath: "long/path", width: width, mode: mode}, 28,
					func(index int) { chosen = index })
			},
			PaneMenu: func(menu *ui.Menu) { menu.Item("Split Down") },
		})
	}, 144, 120)
	tester.SetLocale("en")
	current := func() ui.Rect {
		crumb, ok := tester.AccessByRole(ui.RoleLink, "Leaf")
		search, searchOK := tester.Find("Search")
		if !ok || !searchOK || crumb.Current != ui.CurrentPage || crumb.Bounds.X+11 < 4 ||
			crumb.Bounds.X+crumb.Bounds.W > search.X-8 {
			t.Fatalf("the narrow path did not settle on the current folder: %+v", crumb)
		}
		return crumb.Bounds
	}
	lastBounds := current()
	pane, ok := tester.Find("Pane")
	if !ok || pane.X+pane.W > 144 || pane.X < lastBounds.X+lastBounds.W {
		t.Fatalf("the overflowing path displaced the pane menu: %+v", pane)
	}
	tester.Scroll(lastBounds.X+lastBounds.W/2, 19, -800, 0)
	root, ok := tester.AccessByRole(ui.RoleLink, "Project")
	if !ok || root.Bounds.X < 0 || root.Bounds.X >= pane.X {
		t.Fatalf("horizontal scrolling did not reveal the first folder: %+v", root)
	}
	tester.ClickAt(root.Bounds.X+4, 19)
	if chosen != 0 {
		t.Fatalf("clicking the revealed folder did not navigate: %d", chosen)
	}
	tester.Scroll(root.Bounds.X+8, 19, 800, 0)
	current()
	tester.SetSize(220, 120)
	current()
}
