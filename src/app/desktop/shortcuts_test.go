package desktop

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

func pressDesktopShortcut(tester *ui.Tester, id string) {
	chord := currentChords(nil, id)[0]
	tester.Key(chord.Modifiers(), chord.Key)
}

func TestFileResultKeyboardSelectionAndContext(t *testing.T) {
	for _, mode := range []string{"Details", "Grid", "Tree", fileColumnsMode} {
		t.Run(mode, func(t *testing.T) {
			const count = 28
			root := library.Root{ID: "root", Path: t.TempDir()}
			group := newFilePaneGroup("files", library.ViewState{RootID: root.ID, Directory: ".", Mode: mode})
			pane := group.first()
			pane.entries = make(map[int64]library.Entry)
			for i := range count {
				id, name := int64(i+1), fmt.Sprintf("File-%02d.txt", i)
				pane.rows = append(pane.rows, library.Reference{ID: id, Name: name})
				pane.entries[id] = library.Entry{
					ID: id, Name: name, Relative: name, RootID: root.ID, Type: library.FileType{Provider: "Unregistered"},
				}
			}
			seedTestOutline(pane)
			ready := make(chan struct{})
			close(ready)
			d := &Desktop{
				settings:  library.Settings{Active: "files", Sort: library.DefaultSort()},
				filePanes: map[string]*filePaneGroup{"files": group},
				sessions: map[string]*sessionOpen{"files": {done: ready, value: &library.Session{
					Context: t.Context(), Workspace: library.Workspace{Roots: []library.Root{root}},
				}}},
			}
			d.pluginUI.settings.values = preferences.DefaultDesktop()
			d.shortcutFocus.returnTo = pane
			focused := false
			tester := ui.NewTester(func(c *ui.Context) {
				c.SetMenuPresentation(ui.PopoverMenus)
				*shortcutFrame(c) = d.pluginUI.settings.values.Shortcuts
				d.filePane(c, pane, 760, 420)
				focused = pane.fileKeys.results != nil && pane.fileKeys.results.Focused(c)
				d.operationDialog(c)
			}, 760, 420)
			tester.SetLocale("en")
			check := func(row, selected int) {
				t.Helper()
				if pos, size := pane.fileCursor(), pane.fileKeys.selection.Len(); pos != row || size != selected {
					t.Fatalf("cursor %d and selection %d, want %d and %d", pos, size, row, selected)
				}
			}
			tester.Key(0, ui.KeyHome)
			check(0, 1)
			tester.Key(0, ui.KeyEnd)
			check(count-1, 1)
			tester.Key(0, ui.KeyPageUp)
			if pos := pane.fileCursor(); pos < 0 || pos >= count-1 || pane.fileKeys.selection.Len() != 1 {
				t.Fatalf("Page Up did not move the selection: %d", pos)
			}
			tester.Key(0, ui.KeyHome)
			tester.Key(ui.Shift, ui.KeyEnd)
			check(count-1, count)
			pressDesktopShortcut(tester, "rename")
			if d.operation.open {
				t.Fatal("a multi-selection started a single-item operation")
			}
			tester.Key(0, ui.KeyHome)
			cursorDown := currentChords(nil, "move_cursor")[1]
			tester.Key(cursorDown.Modifiers(), cursorDown.Key)
			added := pane.fileCursor()
			if added <= 0 || pane.fileKeys.selection.Len() != 1 || pane.fileKeys.selection.Has(pane.fileRowKey(added)) {
				t.Fatal("moving the cursor changed its selection")
			}
			pressDesktopShortcut(tester, "toggle_selection")
			check(added, 2)
			pressDesktopShortcut(tester, "toggle_selection")
			check(added, 1)
			pressDesktopShortcut(tester, "select_all")
			if pane.fileKeys.selection.Len() != count {
				t.Fatal("Select all did not include every item")
			}
			tester.Key(0, ui.KeyHome)
			pressDesktopShortcut(tester, "context_menu")
			action, ok := tester.AccessByRole(ui.RoleMenuItem, "Rename")
			if !ok || action.Disabled || action.KeyShortcuts == "" {
				t.Fatalf("keyboard did not open the current row menu with Rename and its shortcut: %+v", action)
			}
			tester.Key(0, ui.KeyEscape)
			pressDesktopShortcut(tester, "rename")
			if !d.operation.open || d.operation.request.Action != library.Rename || d.operation.request.Source.ID != 1 {
				t.Fatalf("Escape and Rename: focused=%t, cursor=%d, selection=%d, operation=%q, source=%d, open=%t",
					focused, pane.fileCursor(), pane.fileKeys.selection.Len(), d.operation.request.Action,
					d.operation.request.Source.ID, d.operation.open)
			}
			tester.Key(ui.Cmd, ui.KeyA)
			if pane.fileKeys.selection.Len() != 1 {
				t.Fatal("Select all acted on the pane behind the rename dialog")
			}
			tester.Key(0, ui.KeyEscape)
			overrides, err := (*shortcuts.Overrides)(nil).Apply(shortcuts.Patch{Bindings: map[string][]string{
				"rename": {"Shift+F8"}, "select_all": {"F8"}, "move": {"F7", "ArrowDown", "ArrowLeft", "ArrowRight"},
				"context_menu": {"F9"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			d.pluginUI.settings.values.Shortcuts = overrides
			tester.Frame()
			tester.Key(0, ui.KeyDown)
			below := pane.fileCursor()
			if below < 1 {
				t.Fatal("the unchanged down binding did not move the selection")
			}
			tester.Key(0, ui.KeyUp)
			check(below, 1)
			tester.Key(0, ui.KeyF7)
			check(0, 1)
			pressDesktopShortcut(tester, "select_all")
			check(0, 1)
			tester.Key(0, ui.KeyF8)
			check(0, count)
			tester.Key(0, ui.KeyHome)
			pressDesktopShortcut(tester, "rename")
			if d.operation.open {
				t.Fatal("the native rename key was still active")
			}
			tester.Key(ui.Shift, ui.KeyF8)
			if !d.operation.open || d.operation.request.Source.ID != 1 {
				t.Fatal("the replacement rename key did not open the focused file")
			}
			tester.Key(0, ui.KeyEscape)
			pressDesktopShortcut(tester, "context_menu")
			if _, found := tester.AccessByRole(ui.RoleMenuItem, "Rename"); found {
				t.Fatal("the old context-menu key still opened a file menu")
			}
			tester.Key(0, ui.KeyF9)
			action, ok = tester.AccessByRole(ui.RoleMenuItem, "Rename")
			if !ok || action.Disabled || action.KeyShortcuts == "" {
				t.Fatalf("the new context-menu key did not open the file menu: %+v", action)
			}

			tester.Key(0, ui.KeyEscape)
			overrides, err = overrides.Apply(shortcuts.Patch{Bindings: map[string][]string{"rename": {}}})
			if err != nil {
				t.Fatal(err)
			}
			d.pluginUI.settings.values.Shortcuts = overrides
			tester.Frame()
			tester.Key(ui.Shift, ui.KeyF8)
			if d.operation.open {
				t.Fatal("the cleared binding still called Rename")
			}
		})
	}
}

func TestShortcutSettingsKeyboardNavigation(t *testing.T) {
	d := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
		page: "general", values: preferences.DefaultDesktop(),
	}}}
	tester := ui.NewTester(d.view, 1024, 650)
	tester.SetLocale("en")
	if err := tester.Click("Search menus"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyDown)
	if !tester.Focused("Application preferences") {
		t.Fatal("Down did not enter the Settings menu")
	}
	tester.Key(0, ui.KeyRight)
	for range 3 {
		tester.Key(0, ui.KeyDown)
	}
	tester.Key(0, ui.KeyEnter)
	if d.pluginUI.settings.page != "shortcuts" || !tester.HasText("Navigation and selection") ||
		!tester.HasText(shortcutText(currentChords(nil, "move"))) {
		t.Fatal("the keyboard did not open the displayed shortcut reference")
	}
	tester.SetLocale("zh-Hans")
	if !tester.HasText("导航与选择") {
		t.Fatal("the shortcut group is not localized")
	}
}

func TestCustomizedSearchKeepsTextEditingAndUsesItsNewClearKey(t *testing.T) {
	bindings, err := (*shortcuts.Overrides)(nil).Apply(shortcuts.Patch{Bindings: map[string][]string{
		"search": {"F8"}, "clear_search": {"F7"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var toolbar explorerToolbarState
	var query string
	exited := false
	tester := ui.NewTester(func(c *ui.Context) {
		*shortcutFrame(c) = bindings
		explorerToolbar(c, &toolbar, 760, explorerToolbarOptions{
			Search: &query, SearchShortcut: true, SearchExit: func() { exited = true },
		})
	}, 760, 240)
	tester.SetLocale("en")
	tester.Key(0, ui.KeyF8)
	if !tester.Focused("Search files") {
		t.Fatal("the replacement search key did not focus the input")
	}
	tester.Type("example")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("file")
	tester.Key(0, ui.KeyEscape)
	if query != "file" || exited {
		t.Fatalf("text editing or the replaced Escape key changed search: %q, exited=%t", query, exited)
	}
	tester.Key(0, ui.KeyF7)
	if query != "" || exited {
		t.Fatalf("the new clear binding did not clear the query: %q, exited=%t", query, exited)
	}
	tester.Key(0, ui.KeyF7)
	if !exited {
		t.Fatal("the new clear binding did not exit an empty search")
	}
}

func TestCustomizedTerminalFocusPreservesShellInput(t *testing.T) {
	bindings, err := (*shortcuts.Overrides)(nil).Apply(shortcuts.Patch{Bindings: map[string][]string{"focus_next": {"F7"}}})
	if err != nil {
		t.Fatal(err)
	}
	d := &Desktop{}
	d.pluginUI.settings.values.Shortcuts = bindings
	if d.terminalShortcut(0, ui.KeyF6) || d.terminalShortcut(ui.Ctrl, ui.KeyC) || d.terminalShortcut(0, ui.KeyA) {
		t.Fatal("the terminal intercepted the old shortcut or ordinary shell input")
	}
	if !d.terminalShortcut(0, ui.KeyF7) || d.shortcutFocus.cycle != 1 {
		t.Fatal("the remapped workspace focus key did not run in the terminal")
	}
}

func TestExtensionFilterKeyboardSelectionAndFocus(t *testing.T) {
	d, pane := &Desktop{}, &browser{}
	pane.fileFilter.options = prepareFileFilterOptions(plugins.FileExtensionOptions{
		Complete: true, Unregistered: []string{".abc", ".def"},
	})
	tester := ui.NewTester(func(c *ui.Context) {
		explorerToolbar(c, &pane.toolbarState, 590, explorerToolbarOptions{
			SearchShortcut: true,
			Filter:         func(c *ui.Context) { d.renderFileFilter(c, pane, nil, false) },
			FilterOpened: func() {
				pane.fileFilter.resetGroupExpansion()
				pane.fileFilter.queryInput.Focus(c)
			},
		})
	}, 590, 415)
	tester.SetLocale("en")
	pressDesktopShortcut(tester, "filter")
	if !tester.Focused("Search extensions") {
		t.Fatal("the filter shortcut did not focus extension search")
	}
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyRight)
	if !tester.HasText(".abc") {
		t.Fatal("Right did not expand the focused group")
	}
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeySpace)
	if !slices.Equal(pane.fileFilter.selected, []string{".abc"}) {
		t.Fatalf("Space did not toggle the focused extension: %v", pane.fileFilter.selected)
	}
	tester.Key(0, ui.KeyLeft)
	tester.Key(0, ui.KeyEnter)
	if !slices.Equal(pane.fileFilter.selected, []string{".abc", ".def"}) {
		t.Fatalf("Enter did not select the rest of the group: %v", pane.fileFilter.selected)
	}
	tester.Key(0, ui.KeyEscape)
	if pane.toolbarState.filterOpen || !tester.Focused("Filter") {
		t.Fatal("Escape did not restore focus to the filter button")
	}
}
