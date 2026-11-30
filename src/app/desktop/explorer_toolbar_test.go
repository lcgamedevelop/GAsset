package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestExplorerToolbarLayoutThresholds(t *testing.T) {
	for _, test := range []struct {
		width, fontSize float32
		want            explorerToolbarLayout
	}{
		{175, 13, explorerToolbarMinimal},
		{176, 13, explorerToolbarNarrow},
		{459, 13, explorerToolbarNarrow},
		{460, 13, explorerToolbarCompact},
		{659, 13, explorerToolbarCompact},
		{660, 13, explorerToolbarFull},
		{660, 10, explorerToolbarFull},
		{351, 26, explorerToolbarMinimal},
		{352, 26, explorerToolbarNarrow},
		{919, 26, explorerToolbarNarrow},
		{920, 26, explorerToolbarCompact},
		{1319, 26, explorerToolbarCompact},
		{1320, 26, explorerToolbarFull},
	} {
		if got := explorerToolbarLayoutFor(test.width, test.fontSize); got != test.want {
			t.Errorf("width %.0f font %.0f: got %v, want %v", test.width, test.fontSize, got, test.want)
		}
	}
}

func TestExplorerToolbarFitsOneRow(t *testing.T) {
	for _, test := range []struct {
		name        string
		width       int
		show        []string
		hide        []string
		searchWidth float32
	}{
		{"full", 660, []string{"Back", "Forward", "Parent folder", "Path", "Search files", "Filter", "List", "Icons", "Tree", "Columns", "Pane"},
			[]string{"Layout", "Search", "Inspector"}, 180},
		{"compact", 460, []string{"Back", "Forward", "Parent folder", "Path", "Search files", "Filter", "Layout", "Pane"},
			[]string{"List", "Icons", "Tree", "Columns", "Inspector"}, 120},
		{"narrow", 176, []string{"Path", "Search", "Filter", "Pane"},
			[]string{"Back", "Forward", "Parent folder", "Search files", "Layout", "Inspector"}, 0},
		{"minimal", 144, []string{"Current folder", "Search", "Filter", "Pane"},
			[]string{"Path", "Back", "Search files", "Layout", "Inspector"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var state explorerToolbarState
			var query string
			tester := ui.NewTester(func(c *ui.Context) {
				theme := *c.Theme()
				theme.FontSize = 13
				c.SetTheme(&theme)
				explorerToolbar(c, &state, float32(test.width), explorerToolbarOptions{
					Path: func(c *ui.Context, layout explorerToolbarLayout) {
						label := "Path"
						if layout == explorerToolbarMinimal {
							label = "Current folder"
						}
						ui.Row(c).FillWidth().Height(28).Label(label)
					},
					Search:   &query,
					PaneMenu: func(menu *ui.Menu) { menu.Item("Split Down") },
				})
			}, test.width, 140)
			tester.Frame()
			toolbar, ok := tester.Find("Files")
			if !ok || toolbar.H != 32 {
				t.Fatalf("expected a 32 px toolbar, got %+v (found %v)", toolbar, ok)
			}
			for _, label := range test.show {
				bounds, ok := tester.Find(label)
				if !ok || bounds.W <= 0 || bounds.X < toolbar.X || bounds.X+bounds.W > toolbar.X+toolbar.W ||
					bounds.Y < toolbar.Y || bounds.Y+bounds.H > toolbar.Y+toolbar.H {
					t.Errorf("%q should fit in the toolbar: %+v (found %v)", label, bounds, ok)
				}
			}
			for _, label := range test.hide {
				if _, ok := tester.Find(label); ok {
					t.Errorf("unexpected %q", label)
				}
			}
			if test.searchWidth > 0 {
				path, _ := tester.Find("Path")
				search, _ := tester.Find("Search files")
				if gap := search.X - (path.X + path.W); gap != 8 {
					t.Errorf("got %g px path-to-search gap, want 8", gap)
				}
				if search.W != test.searchWidth {
					t.Errorf("got %g px search field, want %g", search.W, test.searchWidth)
				}
			}
		})
	}
}

func TestExplorerToolbarSearchFocusAcrossWidths(t *testing.T) {
	var state explorerToolbarState
	var query string
	changes, outsideClicks := 0, 0
	tester := ui.NewTester(func(c *ui.Context) {
		width, _ := c.Size()
		ui.Column(c).Fill().Children(func() {
			explorerToolbar(c, &state, width, explorerToolbarOptions{
				Search: &query, SearchShortcut: true, SearchChanged: func() { changes++ },
			})
			ui.Spacer(c)
			ui.Button(c, "Outside").OnClick(func() { outsideClicks++ })
		})
	}, 690, 180)
	tester.Key(ui.Cmd, ui.KeyF)
	if !tester.Focused("Search files") {
		t.Fatal("shortcut did not focus inline search")
	}
	tester.Type("find")
	tester.SetSize(300, 180)
	if !state.searchOpen || !tester.Focused("Search files") || query != "find" {
		t.Fatalf("resize should reopen focused search as a popover, got open=%v focused=%v value=%q",
			state.searchOpen, tester.Focused("Search files"), query)
	}
	tester.Type(" more")
	tester.SetSize(690, 180)
	if state.searchOpen || !tester.Focused("Search files") || query != "find more" || changes != 2 {
		t.Fatalf("resize should return focus inline, got open=%v focused=%v value=%q changes=%d",
			state.searchOpen, tester.Focused("Search files"), query, changes)
	}

	tester.SetSize(300, 180)
	tester.Key(0, ui.KeyEscape)
	if state.searchOpen || !tester.Focused("Search") || query != "find more" {
		t.Fatalf("Escape should close the popover and refocus its button, got open=%v focused=%v value=%q",
			state.searchOpen, tester.Focused("Search"), query)
	}
	tester.Key(ui.Cmd, ui.KeyF)
	if !state.searchOpen || !tester.Focused("Search files") {
		t.Fatal("shortcut did not reopen search in narrow layout")
	}
	if err := tester.Click("Outside"); err != nil {
		t.Fatal(err)
	}
	if state.searchOpen || outsideClicks != 1 {
		t.Fatalf("outside click should dismiss search and reach the button, got open=%v clicks=%d", state.searchOpen, outsideClicks)
	}
}

func TestExplorerToolbarActionsWithCompactMenu(t *testing.T) {
	var state explorerToolbarState
	var query string
	mode := "Details"
	calls := 0
	tester := ui.NewTester(func(c *ui.Context) {
		explorerToolbar(c, &state, 500, explorerToolbarOptions{
			Search:    &query,
			Back:      func() { calls++ },
			Layout:    mode,
			SetLayout: func(next string) { mode = next },
			PaneMenu: func(menu *ui.Menu) {
				if menu.Item("Split Down").Chosen() {
					calls++
				}
			},
		})
	}, 500, 200)
	for _, label := range []string{"Back", "Layout", "Tree", "Pane", "Split Down"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 || mode != "Tree" {
		t.Fatalf("got %d command calls, layout %q", calls, mode)
	}
}

func TestExplorerBlankMenuRestoresNarrowPaneActions(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{place: library.ViewState{Directory: ".", Mode: "Details"}}
	var open bool
	tester := ui.NewTester(func(c *ui.Context) {
		width, _ := c.Size()
		pane.toolbarState.layout = explorerToolbarLayoutFor(width, 13)
		menu := ui.ContextMenuBase(c, ui.Box(c).Fill(), &open)
		menu.Popup(func(panel ui.Element) {
			styleFileFolderMenu(c, panel)
			desktop.fileFolderMenuItem(c, menu, "refresh", "Refresh", "refresh", true)
			desktop.fileBlankPaneActions(c, menu, pane)
		})
	}, 375, 440)
	tester.SetLocale("en")
	tester.RightClickAt(10, 50)
	for _, text := range []string{"Navigation", "Layout"} {
		if !tester.HasText(text) {
			t.Errorf("narrow menu is missing %q", text)
		}
	}
	for _, label := range []string{"Layout", "Tree"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if pane.place.Mode != "Tree" {
		t.Fatalf("layout action changed the pane to %q", pane.place.Mode)
	}
	tester.SetSize(170, 440)
	tester.RightClickAt(10, 50)
	for _, text := range []string{"Navigation", "Layout", "Mounted directories", "Edit path"} {
		if !tester.HasText(text) {
			t.Errorf("minimum-width menu is missing %q", text)
		}
	}
	tester.Key(0, ui.KeyEscape)
	for _, width := range []int{655, 700} {
		tester.SetSize(width, 440)
		tester.RightClickAt(10, 50)
		if tester.HasText("Navigation") || tester.HasText("Layout") || tester.HasText("Inspector") {
			t.Fatalf("unexpected action in the blank pane menu at width %d", width)
		}
		tester.Key(0, ui.KeyEscape)
	}
}

func TestFileBlankMenuFitsLargerType(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{place: library.ViewState{Directory: ".", Mode: "Details"}}
	fontSize := float32(13)
	tester := ui.NewTester(func(c *ui.Context) {
		theme := *c.Theme()
		theme.FontSize = fontSize
		theme.Spacing = 38 / 8.0 // Files table surface spacing.
		c.SetTheme(&theme)
		desktop.folderContextMenu(c, ui.Box(c).Fill().Focusable(), pane)
	}, 380, 560)
	tester.SetLocale("en")
	for _, size := range []float32{13, 20, 26} {
		fontSize = size
		tester.Frame()
		tester.RightClickAt(10, 10)
		row, ok := tester.AccessByRole(ui.RoleMenuItem, "New folder")
		if !ok || row.Bounds.H < 32 {
			t.Fatalf("font %.0f: wanted at least 32 points of row height, got %+v (found %v)", size, row.Bounds, ok)
		}
		if size == 13 && row.Bounds.H != 32 {
			t.Errorf("default type: wanted a 32-point menu row, got %+v", row.Bounds)
		}
		label, visible := tester.Find("New folder")
		if !visible || label.Y < row.Bounds.Y || label.Y+label.H > row.Bounds.Y+row.Bounds.H {
			t.Errorf("font %.0f: wanted the label within the row, got label %+v (found %v) and row %+v",
				size, label, visible, row.Bounds)
		}
		tester.Key(0, ui.KeyEscape)
	}
}

func TestFileBlankMenuOffersSortOnlyWithoutColumnHeaders(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{place: library.ViewState{Directory: "."}}
	tester := ui.NewTester(func(c *ui.Context) {
		desktop.folderContextMenu(c, ui.Box(c).Fill(), pane)
	}, 380, 560)
	tester.SetLocale("en")
	for _, mode := range []string{"Details", "Tree", "Grid"} {
		pane.place.Mode = mode
		tester.RightClickAt(10, 10)
		if got := tester.HasText("Sort"); got != (mode == "Grid") {
			t.Errorf("layout %s: Sort visible = %v", mode, got)
		}
		tester.Key(0, ui.KeyEscape)
	}
}
