package desktop

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestFileInformationHoverAndDetailsInEachLayout(t *testing.T) {
	for _, mode := range []string{"Details", "Grid", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			root := library.Root{ID: "root", Path: t.TempDir()}
			workspace := library.Workspace{ID: "files", Name: "Files", Roots: []library.Root{root}}
			group := newFilePaneGroup(workspace.ID, library.ViewState{RootID: root.ID, Directory: ".", Mode: mode})
			pane := group.first()
			pane.entries = make(map[int64]library.Entry)
			for _, entry := range []library.Entry{
				{ID: 1, RootID: root.ID, Name: "notes.txt", Relative: "notes.txt", Size: 512},
				{ID: 2, RootID: root.ID, Name: "guide.txt", Relative: "guide.txt", Size: 1536},
			} {
				entry.Type = library.UnregisteredType(entry.Name)
				pane.rows = append(pane.rows, entry.Reference())
				pane.entries[entry.ID] = entry
			}
			seedTestOutline(pane)
			ready := make(chan struct{})
			close(ready)
			d := &Desktop{
				settings:  library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}, Sort: library.DefaultSort()},
				filePanes: map[string]*filePaneGroup{workspace.ID: group},
				sessions:  map[string]*sessionOpen{workspace.ID: {done: ready, value: &library.Session{Context: t.Context(), Workspace: workspace}}},
				pluginUI:  pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
			}
			tester := ui.NewTester(func(c *ui.Context) {
				width, height := c.Size()
				d.filePane(c, pane, width, height)
			}, 900, 420)
			tester.SetLocale("en")
			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			occurrences := func(name string) int {
				count := 0
				for _, label := range tester.Texts() {
					if label == name {
						count++
					}
				}
				return count
			}
			hover := func(name string) {
				t.Helper()
				bounds, ok := tester.Find(name)
				if !ok {
					t.Fatalf("missing %q", name)
				}
				tester.Move(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				tester.Advance(time.Second)
			}
			if tester.HasText("Inspector") || tester.HasText("Open Details") {
				t.Fatal("Files already exposes a details action while hover information is enabled")
			}
			click("notes.txt")
			before := occurrences("guide.txt")
			hover("guide.txt")
			if !tester.HasText("File size") || occurrences("guide.txt") != before+1 {
				t.Fatal("the card did not show metadata for the hovered file")
			}
			if selected, _ := selectedEntry(pane); selected.Name != "notes.txt" || d.inspector {
				t.Fatal("hover changed the selection or opened the inspector")
			}
			tester.Move(10, 300)
			if tester.HasText("File size") {
				t.Fatal("the card remained after the pointer left the file")
			}

			d.pluginUI.settings.values.FileInfoOnHover = false
			tester.Frame()
			hover("guide.txt")
			if tester.HasText("File size") || d.inspector {
				t.Fatal("disabling hover information still opened a preview")
			}
			click("Open Details")
			path := filepath.Join(root.Path, "notes.txt")
			if !d.inspector || !tester.HasText(path) || !tester.HasText("Copy path") || !tester.HasText("File actions") {
				t.Fatal("the details action did not open the existing inspector for the selected file")
			}
			tester.SetSize(450, 420)
			if tester.HasText(path) {
				t.Fatal("narrowing the pane hid the file list")
			}
			click("Open Details")
			if !tester.HasText(path) {
				t.Fatal("Open Details was unavailable in a narrow pane")
			}
			click("Hide file information")
			if d.inspector || !tester.HasText("Open Details") {
				t.Fatal("closing returned to the wrong file pane state")
			}
		})
	}
}
