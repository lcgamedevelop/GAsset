package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestDarkAddWorkspaceDialogBoundary(t *testing.T) {
	tester, desktop := addWorkspaceDialogTester()
	var bounds ui.Rect
	for _, node := range tester.AccessAll() {
		if node.Role == ui.RoleDialog {
			bounds = node.Bounds
			break
		}
	}
	if bounds.W == 0 || !tester.HasText("Add workspace") {
		t.Fatal("workspace dialog is missing")
	}
	frame := tester.Image()
	x, y := int(bounds.X), int(bounds.Y+bounds.H/2)
	panel := frame.RGBAAt(x+8, y)
	outline := frame.RGBAAt(x, y)
	backdrop := frame.RGBAAt(frame.Bounds().Dx()-20, y)
	if panel.R < backdrop.R+16 || outline.R <= panel.R {
		t.Fatalf("dark dialog needs a distinct surface and outline: panel %v, outline %v, backdrop %v", panel, outline, backdrop)
	}
	if err := tester.Click("Cancel"); err != nil || desktop.addOpen {
		t.Fatalf("cancel did not dismiss the workspace dialog: %v", err)
	}
}

func addWorkspaceDialogTester() (*ui.Tester, *Desktop) {
	desktop := &Desktop{addOpen: true, settings: library.Settings{Sort: library.DefaultSort()}}
	pane := &browser{
		selected: -1, place: library.ViewState{Mode: "Details"}, order: ui.SortOrder{Column: "name"},
		entries: make(map[int64]library.Entry),
	}
	for i, name := range []string{"AnimalMatchGame", "AnimalMerge", "ConfigData", "Materials", "Prefabs", "LevelGame", "RopeRescue",
		"RaceLine", "SeatFill", "RelicPuzzle", "HotSpring", "ImageSwap"} {
		id := int64(i + 1)
		entry := library.Entry{ID: id, Name: name, RootID: "test", Relative: name, Directory: true,
			Folder: &library.FolderSummary{State: library.FolderReady, Bytes: (id + 3) * (1 << 20)}}
		pane.entries[id] = entry
		pane.rows = append(pane.rows, entry.Reference())
	}
	tester := ui.NewTester(func(c *ui.Context) {
		theme := graphiteTheme(c.Theme())
		c.SetTheme(&theme)
		width, height := c.Size()
		desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
		desktop.addDialog(c)
	}, 860, 380)
	tester.SetLocale("en")
	tester.SetDark(true)
	return tester, desktop
}
