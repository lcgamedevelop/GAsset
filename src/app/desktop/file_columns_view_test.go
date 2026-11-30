package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestFileColumnsKeepCommonParentsAndScrollToNewFolders(t *testing.T) {
	place := library.ViewState{RootID: "root", Directory: "Assets", Mode: fileColumnsMode}
	group := newFilePaneGroup("studio", place)
	pane := group.first()
	d := &Desktop{
		settings:  library.Settings{Active: "studio"},
		filePanes: map[string]*filePaneGroup{"studio": group},
		pluginUI:  pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
	}
	publish := func(entries ...library.Entry) {
		pane.rows = make([]library.Reference, 0, len(entries))
		pane.entries = make(map[int64]library.Entry, len(entries))
		for _, entry := range entries {
			pane.rows = append(pane.rows, entry.Reference())
			pane.entries[entry.ID] = entry
		}
	}
	characters := library.Entry{ID: 1, Name: "Characters", Directory: true}
	environments := library.Entry{ID: 2, Name: "Environments", Directory: true}
	prefabs := library.Entry{ID: 3, Name: "Prefabs", Directory: true}
	publish(characters, environments)
	tester := ui.NewTester(func(c *ui.Context) {
		width, _ := c.Size()
		d.fileColumnResults(c, pane, width)
	}, 480, 240)
	tester.SetLocale("en")
	visit := func(directory string, historyIndex int, entries ...library.Entry) {
		d.commitPath(pane, library.MountedFolder{RootID: place.RootID, Relative: directory}, pathRequest{historyIndex: historyIndex})
		publish(entries...)
		tester.Frame()
	}
	row := func(name string) ui.AccessInfo {
		t.Helper()
		value, found := tester.AccessByRole(ui.RoleListItem, name)
		if !found {
			t.Fatalf("missing file row %q", name)
		}
		return value
	}

	visit("Assets/Characters", -1, prefabs)
	first := pane.columns.trail[0]
	if parent, child := row("Characters"), row("Prefabs"); !parent.Selected || child.Bounds.X <= parent.Bounds.X {
		t.Fatalf("expected adjacent folder levels with the parent selected: %+v, %+v", parent, child)
	}
	visit("Assets/Characters/Prefabs", -1, library.Entry{ID: 4, Name: "Hero.prefab"})
	leaf := row("Hero.prefab")
	if leaf.Bounds.X < 0 || leaf.Bounds.X+leaf.Bounds.W > 480 || pane.columns.scroll.X == 0 {
		t.Fatalf("the new column did not scroll into view: %+v", leaf)
	}
	tester.Scroll(300, 150, -800, 0)
	if parent := row("Characters"); !parent.Selected || parent.Bounds.X < 0 {
		t.Fatalf("horizontal scrolling did not restore the parent: %+v", parent)
	}

	visit("Assets/Environments", -1)
	if len(pane.columns.trail) != 2 || pane.columns.trail[0] != first || !row("Environments").Selected {
		t.Fatal("switching branches did not retain the common column or select the new branch")
	}
	if tester.HasText("Hero.prefab") {
		t.Fatal("the previous branch is still visible")
	}
	visit("Assets/Characters/Prefabs", 2, library.Entry{ID: 4, Name: "Hero.prefab"})
	if len(pane.columns.trail) != 3 || pane.columns.trail[0] != first || !row("Characters").Selected || !tester.HasText("Hero.prefab") {
		t.Fatal("back did not rebuild the previous branch")
	}
}
