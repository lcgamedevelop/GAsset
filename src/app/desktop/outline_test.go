package desktop

import (
	"image/color"
	"maps"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func seedTestOutline(pane *browser) {
	pane.tree.reset(treeRoot(pane), pane.rows, slices.Collect(maps.Values(pane.entries)))
}

func TestTreeFolderDisclosureTogglesAndChangesArtwork(t *testing.T) {
	desktop := &Desktop{settings: library.Settings{Sort: library.DefaultSort()}}
	pane := &browser{place: library.ViewState{Mode: "Tree"}, order: ui.SortOrder{Column: "name"}}
	pane.tree.reset(treeRoot(pane), []library.Reference{{ID: 1, Name: "docs", Directory: true}}, nil)
	pane.tree.replaceBranch(library.MountedPathKey{Relative: "docs"},
		[]library.Reference{{ID: 2, Name: "architecture.md"}}, nil)
	tester := ui.NewTester(func(c *ui.Context) {
		theme := graphiteTheme(c.Theme())
		c.SetTheme(&theme)
		width, height := c.Size()
		desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 980, 220)
	tester.SetLocale("en")
	row, found := tester.Find("docs")
	if !found || tester.HasText("architecture.md") {
		t.Fatal("the initial tree must show a collapsed docs folder")
	}
	centerY := row.Y + row.H/2
	arrowX := row.X + 28
	folderPixels := func() [16 * 16]color.RGBA {
		var pixels [16 * 16]color.RGBA
		frame := tester.Image()
		for y := range 16 {
			for x := range 16 {
				pixels[y*16+x] = frame.RGBAAt(int(row.X)+40+x, int(centerY)-8+y)
			}
		}
		return pixels
	}
	closed := folderPixels()

	tester.ClickAt(arrowX, centerY)
	if !tester.HasText("architecture.md") {
		t.Fatal("clicking the disclosure indicator did not expand the folder")
	}
	tester.Move(0, 0)
	if folderPixels() == closed {
		t.Fatal("the expanded folder did not use its open artwork")
	}
	tester.ClickAt(arrowX, centerY)
	if tester.HasText("architecture.md") {
		t.Fatal("clicking the disclosure indicator did not collapse the folder")
	}
	tester.Move(0, 0)
	if folderPixels() != closed {
		t.Fatal("closing the folder did not restore its closed artwork")
	}

	tester.ClickAt(row.X+120, centerY)
	tester.Key(0, ui.KeyRight)
	if !tester.HasText("architecture.md") {
		t.Fatal("Right did not expand the selected folder")
	}
	tester.Key(0, ui.KeyLeft)
	if tester.HasText("architecture.md") {
		t.Fatal("Left did not collapse the selected folder")
	}
}
