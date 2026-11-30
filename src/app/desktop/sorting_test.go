package desktop

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestFileColumnsStayWithPaneAcrossListAndTree(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{selected: -1, place: library.ViewState{Mode: "Details"}}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 960, 560)
	tester.Frame()
	tester.RightClickAt(900, 20)
	if !tester.HasText("Visible columns") {
		t.Fatalf("blank header did not open the column menu: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	if err := tester.RightClick("Type"); err != nil {
		t.Fatal(err)
	}
	title, ok := tester.Find("Visible columns")
	if !ok || !tester.HasText("Created") || !tester.HasText("Tags") {
		t.Fatalf("column menu is missing its title or optional columns: %v", tester.Texts())
	}
	// The compact controls are eighteen DIPs tall and remain open while
	// changing several columns. Clicking the disabled name row has no effect.
	first := title.Y + title.H/2 + 21
	tester.ClickAt(title.X+1, first)
	if pane.visibleColumns != nil {
		t.Fatal("Name can be hidden")
	}
	for _, index := range []int{1, 4, 5, 1} {
		tester.ClickAt(title.X+1, first+18*float32(index))
		if !tester.HasText("Visible columns") {
			t.Fatal("column menu closed while changing its columns")
		}
	}
	tester.Key(0, ui.KeyEscape)
	pane.place.Mode = "Tree"
	tester.Frame()
	// Right-click the empty Tree header without requiring a loaded row.
	if err := tester.RightClick("Name"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, col := range pane.currentFileColumns() {
		got = append(got, col.ID)
	}
	if want := []string{"name", "size", "modified", "created", "tags", "type"}; !slices.Equal(got, want) {
		t.Fatalf("column selection order: %v", got)
	}
	if err := tester.Click("Reset columns"); err != nil {
		t.Fatal(err)
	}
	if pane.visibleColumns != nil || len(pane.currentFileColumns()) != 4 {
		t.Fatalf("default columns did not return: %v", pane.currentFileColumns())
	}
}

func TestFileTableFrameAndResizeLimits(t *testing.T) {
	for _, mode := range []string{"Details", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			desktop := &Desktop{settings: library.Settings{Sort: library.SortSpec{Field: library.SortName}}}
			pane := &browser{selected: -1, place: library.ViewState{Mode: mode},
				order: ui.SortOrder{Column: string(library.SortName)}}
			pane.rows = []library.Reference{{ID: 1, Name: "Example.txt"}}
			pane.entries = map[int64]library.Entry{1: {ID: 1, Name: "Example.txt"}}
			seedTestOutline(pane)
			var font float32 = 13
			tester := ui.NewTester(func(c *ui.Context) {
				theme := graphiteTheme(c.Theme())
				theme.FontSize = font
				c.SetTheme(&theme)
				width, height := c.Size()
				desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
			}, 1150, 300)
			tester.Frame()
			header := func(width float32) ui.Rect {
				name, ok := tester.AccessByRole(ui.RoleColumnHeader, "Name")
				if !ok || name.Bounds.X != 1 || name.Bounds.W < width-1 || name.Bounds.W > width+1 {
					t.Fatalf("expected framed Name column of width %g: %+v", width, name.Bounds)
				}
				return name.Bounds
			}
			initial := header(587)
			modified, ok := tester.AccessByRole(ui.RoleColumnHeader, "Modified")
			if !ok || modified.Bounds.X+modified.Bounds.W < 1148 {
				t.Fatalf("default columns did not fill the wide table: %+v", modified.Bounds)
			}
			pixel := tester.Image().At(0, 150)
			r, g, b, _ := pixel.RGBA()
			if r != 222*257 || r != g || r != b {
				t.Fatalf("missing one-point table border: %v", pixel)
			}
			row, ok := tester.Access("Example.txt")
			if !ok || row.Bounds.H != 26 || row.Bounds.Y != initial.Y+initial.H+1 {
				t.Fatalf("unexpected default table row position: %+v", row.Bounds)
			}
			font = 20
			tester.Frame()
			row, ok = tester.Access("Example.txt")
			if !ok || row.Bounds.H != 32 || row.Bounds.Y != initial.Y+initial.H+1 {
				t.Fatalf("unexpected enlarged table row position: %+v", row.Bounds)
			}
			drag := func(col ui.Rect, to float32) {
				x, y := col.X+col.W-1, col.Y+col.H/2
				tester.Press(x, y)
				tester.Move(to, y)
				tester.Release(to, y)
			}
			drag(initial, 10)
			drag(header(120), 1070)
			header(900)
		})
	}
}

func TestFolderSizeStatesStayDistinct(t *testing.T) {
	for _, check := range []struct {
		state library.FolderState
		want  string
	}{
		{library.FolderReady, "0 B"}, {library.FolderPending, "Calculating"},
		{library.FolderPartial, "Incomplete"}, {library.FolderUnavailable, "Unavailable"},
	} {
		entry := library.Entry{Directory: true, Folder: &library.FolderSummary{State: check.state}}
		if got := entrySizeInLocale("en", entry); got != check.want {
			t.Fatalf("%s displayed %q", check.state, got)
		}
	}
}

func TestFolderSizeSpinnerInFileTable(t *testing.T) {
	for _, mode := range []string{"Details", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			tester, pane := folderSizeTableTester(mode)
			pending := tester.Image()
			tester.Advance(150 * time.Millisecond)
			if bytes.Equal(pending.Pix, tester.Image().Pix) {
				t.Fatal("pending folder size should display an animated spinner")
			}
			entry := pane.entries[1]
			entry.Folder = &library.FolderSummary{State: library.FolderReady, Bytes: 512}
			pane.entries[1] = entry
			if mode == "Tree" {
				pane.tree.replaceBranch(pane.tree.root, pane.rows, []library.Entry{entry})
			}
			tester.Frame()
			if _, ok := tester.AccessByRole(ui.RoleProgress, "Calculating"); ok || !tester.HasText("512 B") {
				t.Fatal("completed size should replace the spinner")
			}
		})
	}
}

func folderSizeTableTester(mode string) (*ui.Tester, *browser) {
	desktop := &Desktop{settings: library.Settings{Sort: library.DefaultSort()}}
	entry := library.Entry{ID: 1, RootID: "test", Name: "RelicPuzzle", Relative: "RelicPuzzle", Directory: true,
		Folder: &library.FolderSummary{State: library.FolderPending}}
	pane := &browser{
		selected: -1, place: library.ViewState{Mode: mode}, order: ui.SortOrder{Column: "name"},
		rows: []library.Reference{entry.Reference()}, entries: map[int64]library.Entry{entry.ID: entry},
	}
	seedTestOutline(pane)
	tester := ui.NewTester(func(c *ui.Context) {
		theme := graphiteTheme(c.Theme())
		c.SetTheme(&theme)
		width, height := c.Size()
		desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 700, 88)
	tester.SetLocale("en")
	return tester, pane
}

func TestFolderSizeLabelsInOffscreenInspector(t *testing.T) {
	desktop := &Desktop{inspections: make(map[assetKey]assetInspection)}
	pane := &browser{
		selected: 0, place: library.ViewState{Mode: "Details"},
		rows:    []library.Reference{{ID: 1, Name: "Empty", Directory: true}},
		entries: map[int64]library.Entry{1: {ID: 1, Name: "Empty", Directory: true, Folder: &library.FolderSummary{State: library.FolderReady}}},
	}
	tester := ui.NewTester(func(c *ui.Context) { desktop.inspect(c, pane) }, 360, 560)
	tester.Frame()
	if !tester.HasText("File size") || !tester.HasText("0 B") {
		t.Fatal("empty folder size is absent from the inspector")
	}
	for _, state := range []library.FolderState{library.FolderPending, library.FolderPartial, library.FolderUnavailable} {
		entry := pane.entries[1]
		entry.Folder = &library.FolderSummary{State: state}
		pane.entries[1] = entry
		tester.Frame()
		if !tester.HasText(entrySizeInLocale("en", entry)) || !tester.HasText("Calculate size") {
			t.Fatalf("missing size state or retry action: %s", state)
		}
	}
}

func TestFileInspectorPreservesListAndPanelWidths(t *testing.T) {
	pane := &browser{
		selected: 0, place: library.ViewState{Mode: "Details"},
		rows:    []library.Reference{{ID: 1, Name: "Example.txt"}},
		entries: map[int64]library.Entry{1: {ID: 1, Name: "Example.txt", Size: 5}},
	}
	desktop := &Desktop{focused: pane, inspector: true}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		desktop.filePane(c, pane, width, height)
	}, 1000, 550)
	tester.Frame()
	panel, ok := tester.AccessByRole(ui.RoleMenuButton, "File actions")
	if !ok || panel.Bounds.X < 774 || panel.Bounds.X > 780 {
		t.Fatalf("expected File Info at the default 77 percent split: %+v", panel)
	}
	for _, label := range []string{"Open", "Show in file manager", "Copy path"} {
		action, ok := tester.AccessByRole(ui.RoleButton, label)
		if !ok || action.Bounds.X != panel.Bounds.X || action.Bounds.W != panel.Bounds.W {
			t.Fatalf("%s did not fill the same column as File actions: %+v", label, action)
		}
	}
	tester.SetSize(650, 550)
	if tester.HasText("File actions") {
		t.Fatal("File Info must leave the list usable in a narrower pane")
	}
	tester.SetSize(651, 550)
	panel, ok = tester.AccessByRole(ui.RoleMenuButton, "File actions")
	if !ok || panel.Bounds.X != 430 || panel.Bounds.W != 212 {
		t.Fatalf("420-point list and 230-point File Info minima did not fit: %+v", panel)
	}
}

func TestFileViewsKeepSelectionOffscreen(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{selected: 2, entries: make(map[int64]library.Entry)}
	for i, name := range []string{"Assets", "Documents", "References", "Textures", "Scenes", "Build", "Plugins", "Sources"} {
		id := int64(i + 1)
		pane.rows = append(pane.rows, library.Reference{ID: id, Name: name, Directory: true})
		pane.entries[id] = library.Entry{ID: id, Name: name, Directory: true, Type: library.FileType{ID: "folder", Label: "Folder", Provider: "Files"}}
	}
	for _, width := range []int{420, 960} {
		for _, mode := range []string{"Grid", "Details", "Grid"} {
			pane.place.Mode = mode
			tester := ui.NewTester(func(c *ui.Context) { desktop.results(c, pane, float32(width)) }, width, 560)
			tester.Frame()
			if pane.selected != 2 || !tester.HasText("Assets") {
				t.Fatalf("%s lost files or selection at width %d", mode, width)
			}
			if directory := os.Getenv("GASSET_TEST_ARTIFACTS"); directory != "" {
				if err := os.MkdirAll(directory, 0o700); err != nil {
					t.Fatal(err)
				}
				file, err := os.Create(filepath.Join(directory, fmt.Sprintf("files-%s-%d.png", mode, width)))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(file, tester.Image())
				_ = file.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
