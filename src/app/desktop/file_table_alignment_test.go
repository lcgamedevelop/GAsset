package desktop

import (
	"fmt"
	"image"
	"path"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestFileTableAlignmentMovesHeadersAndValuesTogether(t *testing.T) {
	for _, mode := range []string{"Details", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			file := library.Entry{ID: 1, Name: "example.png", RootID: "root", Relative: "example.png", Size: 512,
				Modified: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC).UnixNano(),
				Type:     library.FileType{Provider: "Unregistered", ID: "extension:.png", Label: "Raster"}}
			folder := library.Entry{ID: 2, Name: "docs", RootID: "root", Relative: "docs", Directory: true,
				Folder: &library.FolderSummary{State: library.FolderPending}}
			pane := &browser{
				place: library.ViewState{Mode: mode, RootID: "root", Directory: "."}, selected: -1,
				order:          ui.SortOrder{Column: "name"},
				rows:           []library.Reference{file.Reference(), folder.Reference()},
				entries:        map[int64]library.Entry{file.ID: file, folder.ID: folder},
				visibleColumns: slices.Concat(defaultFileColumns, optionalFileColumns[:1]),
			}
			seedTestOutline(pane)
			d := &Desktop{}
			d.pluginUI.settings.values = preferences.DefaultDesktop()
			tester := ui.NewTester(func(c *ui.Context) {
				width, height := c.Size()
				d.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
			}, 1120, 200)
			tester.SetLocale("en")
			rowRole := ui.RoleRow
			if mode == "Tree" {
				rowRole = ui.RoleTreeItem
			}
			first := make(map[string]float32)
			previous := make(map[string]float32)
			headerBounds := make(map[string]ui.Rect)
			for _, alignment := range []preferences.FileTableAlignment{
				preferences.FileTableStart, preferences.FileTableCenter, preferences.FileTableEnd,
			} {
				d.pluginUI.settings.values.FileTableAlignment = alignment
				tester.Frame()
				check := func(label string, x float32) {
					t.Helper()
					switch alignment {
					case preferences.FileTableStart:
						first[label] = x
					case preferences.FileTableCenter:
						if x <= first[label] {
							t.Fatalf("%s did not move to the center: start %g, center %g", label, first[label], x)
						}
					case preferences.FileTableEnd:
						centerOffset := 2*previous[label] - first[label] - x
						if x <= previous[label] || centerOffset < -2 || centerOffset > 2 {
							t.Fatalf("%s start, center, and end positions: %g, %g, %g", label, first[label], previous[label], x)
						}
					}
					previous[label] = x
				}
				frame := tester.Image()
				for _, label := range []string{"Name", "Type", "Size", "Modified", "Created"} {
					header, ok := tester.AccessByRole(ui.RoleColumnHeader, label)
					if !ok || alignment != preferences.FileTableStart && header.Bounds != headerBounds[label] {
						t.Fatalf("%s header changed bounds to %+v", label, header.Bounds)
					}
					headerBounds[label] = header.Bounds
					check(label, float32(fileTableInkStart(t, frame, header.Bounds)))
				}
				row, ok := tester.AccessByRole(rowRole, file.Name)
				if !ok {
					t.Fatalf("missing row %s", file.Name)
				}
				name := headerBounds["Name"]
				check(file.Name, float32(fileTableInkStart(t, frame, ui.Rect{X: name.X, W: name.W, Y: row.Bounds.Y, H: row.Bounds.H})))
				for _, label := range []string{"Raster", "512 B", modified(file), "—"} {
					bounds, ok := tester.Find(label)
					if !ok {
						t.Fatalf("missing cell value %s", label)
					}
					check(label, bounds.X)
				}
				spinner, ok := tester.Find("Calculating")
				if !ok {
					t.Fatal("the pending folder size is missing its spinner")
				}
				check("size spinner", spinner.X)
			}
		})
	}
}

func fileTableInkStart(t *testing.T, frame *image.RGBA, bounds ui.Rect) int {
	t.Helper()
	left, top := int(bounds.X), int(bounds.Y)
	background := frame.RGBAAt(left+4, top+5)
	for x := left + 7; x < int(bounds.X+bounds.W)-7; x++ {
		for y := top + 5; y < int(bounds.Y+bounds.H)-4; y++ {
			if frame.RGBAAt(x, y) != background {
				return x
			}
		}
	}
	t.Fatalf("no content painted inside %+v", bounds)
	return 0
}

func TestNarrowAlignedTreeKeepsDisclosureAndDetailsReachable(t *testing.T) {
	const workspace, rootID = "files", "root"
	group := newFilePaneGroup(workspace, library.ViewState{RootID: rootID, Directory: ".", Mode: "Tree"})
	pane := group.first()
	d := &Desktop{settings: library.Settings{Active: workspace, Sort: library.DefaultSort()},
		filePanes: map[string]*filePaneGroup{workspace: group}}
	d.pluginUI.settings.values = preferences.DefaultDesktop()
	d.pluginUI.settings.values.FileTableAlignment = preferences.FileTableEnd
	d.pluginUI.settings.values.FileInfoOnHover = false
	parent := treeRoot(pane)
	pane.tree.reset(parent, nil, nil)
	var last library.Entry
	for level := range 6 {
		name := fmt.Sprintf("Folder %d with a long caption", level+1)
		last = library.Entry{ID: int64(level + 1), RootID: rootID, Name: name,
			Relative: path.Join(parent.Relative, name), Directory: level < 5}
		pane.tree.replaceBranch(parent, []library.Reference{last.Reference()}, []library.Entry{last})
		parent = library.MountedPathKey{RootID: rootID, Relative: last.Relative}
		if level < 4 {
			pane.tree.outline.Open.Add(treeItem{key: parent})
		}
	}
	pane.tree.outline.List.Columns.Widths = map[string]float32{"name": 120}
	tester := ui.NewTester(func(c *ui.Context) {
		theme := graphiteTheme(c.Theme())
		theme.FontSize = 22
		c.SetTheme(&theme)
		width, height := c.Size()
		d.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 900, 340)
	tester.SetLocale("en")
	branch, ok := tester.AccessByRole(ui.RoleTreeItem, "Folder 5 with a long caption")
	if !ok || tester.HasText(last.Name) {
		t.Fatal("the deepest branch should start collapsed")
	}
	y := branch.Bounds.Y + branch.Bounds.H/2
	tester.ClickAt(30, y)
	if !tester.HasText(last.Name) {
		t.Fatal("the disclosure in the narrow Name column did not expand the deep branch")
	}
	caption := ui.Rect{X: 60, W: 29, Y: branch.Bounds.Y, H: branch.Bounds.H}
	before := fileTableInkStart(t, tester.Image(), caption)
	tester.ClickAt(82, y)
	tester.Move(0, 0)
	if after := fileTableInkStart(t, tester.Image(), caption); after != before {
		t.Fatalf("selecting the row shifted the caption from %d to %d", before, after)
	}
	tester.Key(0, ui.KeyLeft)
	if tester.HasText(last.Name) {
		t.Fatal("Left did not collapse the selected deep branch")
	}
	tester.Key(0, ui.KeyRight)
	if !tester.HasText(last.Name) {
		t.Fatal("Right did not reopen the selected deep branch")
	}
	button, ok := tester.Find("Open Details")
	header, hasHeader := tester.AccessByRole(ui.RoleColumnHeader, "Name")
	if !ok || !hasHeader || button.W != 24 || button.X+button.W > header.Bounds.X+header.Bounds.W {
		t.Fatalf("the details action must fit in Name: button %+v, header %+v", button, header.Bounds)
	}
	if err := tester.Click("Open Details"); err != nil || !d.inspector || !pane.inspectorInPlace {
		t.Fatalf("the narrow row's details button did not open the inspector: %v", err)
	}
}
