package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestSettingsShellUsesSeparateNavigationAndContent(t *testing.T) {
	desktop := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
		page: "files", values: preferences.DefaultDesktop(),
	}}}
	tester := ui.NewTester(desktop.view, 980, 620)
	tester.SetLocale("en")
	tester.Frame()

	back, hasBack := tester.Find("Back to files")
	search, hasSearch := tester.Find("Search menus")
	contentSearch, hasContentSearch := tester.Find("Search settings")
	general, hasGeneral := tester.Find("General")
	title, hasTitle := tester.Find("Files and workspaces / Browsing and display")
	layout, hasLayout := tester.Find("Default file layout")
	openWith, hasOpenWith := tester.Find("Open files on double click")
	if !hasBack || !hasSearch || !hasContentSearch || !hasGeneral || !hasTitle || !hasLayout || !hasOpenWith {
		t.Fatalf("missing settings regions: back %v, menu search %v, content search %v, general %v, title %v, layout %v, open with %v",
			hasBack, hasSearch, hasContentSearch, hasGeneral, hasTitle, hasLayout, hasOpenWith)
	}
	if title.X != 240 || openWith.Y-layout.Y != 65 {
		t.Fatalf("unexpected settings dimensions: title X = %v, open with Y = %v, layout Y = %v", title.X, openWith.Y, layout.Y)
	}
	if back.Y >= search.Y || search.Y >= general.Y || search.X+search.W >= title.X ||
		contentSearch.X <= title.X || contentSearch.Y >= layout.Y || layout.X < title.X || layout.W < 350 {
		t.Fatalf("unexpected settings geometry: back %+v, search %+v, General %+v, title %+v, layout %+v",
			back, search, general, title, layout)
	}

	if err := tester.Click("Back to files"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if desktop.pluginUI.show {
		t.Fatal("back action did not restore the underlying page")
	}
}

func TestConnectionSettingsNavigationKeepsAnAlignedIconColumn(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			desktop := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
				page: "automation", values: preferences.DefaultDesktop(),
				collapsed: map[string]bool{"basic": true, "resources": true, "documents": true, "maintenance": true, "plugins": true},
			}}}
			tester := ui.NewTesterWith(desktop.view, 980, 620, ui.TesterOptions{Dark: locale == "en"})
			tester.SetLocale(locale)
			frame := tester.Image()
			var previous ui.Rect
			for _, page := range []string{"remote_client", "remote_host", "automation", "terminal"} {
				row, ok := tester.Find(settingsLabelFor(locale, settingsPageLabelKey(page)))
				if !ok || row.H != 32 || previous.H != 0 && (row.X != previous.X || int(row.Y)-int(previous.Y) != 32) {
					t.Fatalf("%s navigation row has unexpected bounds: %+v", page, row)
				}
				previous = row
				left, top := int(row.X), int(row.Y)
				background := frame.RGBAAt(left+5, top+16)
				hasIcon := false
				for y := top + 8; y < top+24; y++ {
					for x := left + 10; x < left+26; x++ {
						hasIcon = hasIcon || frame.RGBAAt(x, y) != background
					}
					for x := left + 27; x < left+33; x++ {
						if frame.RGBAAt(x, y) != background {
							t.Fatalf("%s paints into the gap between its icon and label", page)
						}
					}
				}
				if !hasIcon {
					t.Fatalf("%s does not draw its navigation icon", page)
				}
				if page == "automation" && frame.RGBAAt(left+2, top+2) != background {
					t.Fatal("selected navigation row does not use the compact corner radius")
				}
			}
		})
	}
}

func TestSettingsCategoryRowSelectsAndExpandsOnce(t *testing.T) {
	state := settingsState{page: "general", values: preferences.DefaultDesktop(),
		collapsed: map[string]bool{"basic": true, "resources": true, "connections": true, "documents": true, "maintenance": true, "plugins": true}}
	desktop := &Desktop{pluginUI: pluginState{settings: state}}
	tester := ui.NewTester(desktop.pluginSettings, 1160, 890)
	tester.SetLocale("en")
	button := func(label string, expanded bool) ui.Rect {
		t.Helper()
		item, ok := tester.AccessByRole(ui.RoleDisclosure, label)
		if !ok || item.Expanded != expanded || item.Bounds.W < 190 {
			t.Fatalf("category %q has incorrect state: %+v", label, item)
		}
		return item.Bounds
	}
	// Activate the same Performance and maintenance button from its arrow and empty trailing area.
	for i, offset := range []float32{16, 196} {
		bounds := button("Performance and maintenance", i != 0)
		tester.ClickAt(bounds.X+offset, bounds.Y+bounds.H/2)
		button("Performance and maintenance", i == 0)
		if desktop.pluginUI.settings.page != "maintenance" || !tester.HasText("Open Task Center") ||
			!tester.HasText("Cache and cleanup") {
			t.Fatal("Performance and maintenance must show its actual pages regardless of sidebar expansion")
		}
	}
	tester.Key(0, ui.KeySpace)
	button("Performance and maintenance", true)
	if !tester.Focused("Performance and maintenance") {
		t.Fatal("keyboard activation must retain focus on the category")
	}
	if err := tester.Click("Resource tasks"); err != nil {
		t.Fatal(err)
	}
	if desktop.pluginUI.settings.page != "tasks" || !tester.HasText("Open Task Center") || tester.HasText("MCP address") {
		t.Fatal("selecting a child should show only its settings")
	}
	if err := tester.Click("Application preferences"); err != nil {
		t.Fatal(err)
	}
	button("Application preferences", true)
	if desktop.pluginUI.settings.page != "basic" || !tester.HasText("Interface language") || tester.HasText(settingsLabelFor("en", "settings.summary.tasks")) {
		t.Fatal("selecting Preferences must replace the Performance and maintenance overview")
	}
}

func TestSettingsSearchInputsAreIndependent(t *testing.T) {
	desktop := &Desktop{pluginUI: pluginState{settings: settingsState{
		page: "general", values: preferences.DefaultDesktop(), collapsed: map[string]bool{"connections": true},
	}}}
	tester := ui.NewTester(desktop.pluginSettings, 980, 620)
	tester.SetLocale("en")
	enter := func(label, value string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Type(value)
	}
	enter("Search menus", "Terminal")
	state := &desktop.pluginUI.settings
	if state.menuQuery != "Terminal" || state.contentQuery != "" || state.page != "general" ||
		!tester.HasText("Startup page") {
		t.Fatalf("menu search altered the right pane: %+v", state)
	}
	if item, ok := tester.AccessByRole(ui.RoleDisclosure, "Tools and connections"); !ok || !item.Expanded || !state.collapsed["connections"] {
		t.Fatal("menu search did not temporarily reveal the matching System child")
	}
	enter("Search settings", "file layout")
	if state.menuQuery != "Terminal" || state.contentQuery != "file layout" || !tester.HasText("Terminal") ||
		!tester.HasText("Search results") {
		t.Fatalf("content search changed the menu query: %+v", state)
	}
	if _, ok := tester.AccessByRole(ui.RoleMenuButton, "Default file layout"); !ok {
		t.Fatal("content search did not render the matching editable setting")
	}
	if _, ok := tester.AccessByRole(ui.RoleDisclosure, "Application preferences"); ok {
		t.Fatal("content search changed the menu filter")
	}
	if err := tester.Click("Tools and connections"); err != nil {
		t.Fatal(err)
	}
	if state.page != "connections" || state.menuQuery != "Terminal" || state.returnQuery != "file layout" || state.contentQuery != "" {
		t.Fatalf("category selection failed to preserve the content query for return: %+v", state)
	}
	if err := tester.Click("Back to results"); err != nil {
		t.Fatal(err)
	}
	if state.contentQuery != "file layout" || state.menuQuery != "Terminal" {
		t.Fatalf("Back to results did not restore the two queries: %+v", state)
	}
	state.menuQuery = "no matching menu fixture"
	state.contentQuery = "no matching setting fixture"
	tester.Frame()
	if !tester.HasText("No matching menus") || !tester.HasText("No matching settings") {
		t.Fatal("missing independent search empty states")
	}
}

func TestSettingsReopenLocalProviderPageOnRemoteHost(t *testing.T) {
	desktop := &Desktop{pluginUI: pluginState{settings: settingsState{page: "history", values: preferences.DefaultDesktop()}}}
	desktop.remote.active = "resource-server"
	desktop.openSettings()
	tester := ui.NewTester(desktop.pluginSettings, 980, 620)
	tester.SetLocale("en")
	if !desktop.pluginUI.show || desktop.pluginUI.settings.page != "history" || !tester.HasText(settingsLabelFor("en", "settings.local_provider_only")) {
		t.Fatal("remote Settings must explain local-only provider parameters without showing local values")
	}
}

func TestResourceManagementRemovesPreviewFromNavigationAndSearch(t *testing.T) {
	desktop := &Desktop{pluginUI: pluginState{settings: settingsState{
		page: "resources", values: preferences.DefaultDesktop(),
		collapsed: map[string]bool{"basic": true, "connections": true, "maintenance": true, "documents": true, "plugins": true},
	}}}
	tester := ui.NewTester(desktop.pluginSettings, 1030, 800)
	tester.SetLocale("en")
	for _, title := range []string{"Browsing and display", "File operations", "Workspaces and folders", "Ignore rules"} {
		_, button := tester.AccessByRole(ui.RoleButton, title)
		_, heading := tester.AccessByRole(ui.RoleHeading, title)
		if !button || !heading {
			t.Fatalf("missing resource menu or combined section %q", title)
		}
	}
	if tester.HasText("Preview") || tester.HasText("Choose a sample file") {
		t.Fatal("the combined view shows the retired Preview page")
	}
	if err := tester.Click("Ignore rules"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyTab)
	if !tester.Focused("Documents and thumbnails") {
		t.Fatal("keyboard navigation did not advance from Workspaces to System")
	}
	state := &desktop.pluginUI.settings
	state.menuQuery = "Preview"
	state.contentQuery = "Choose a sample file"
	tester.Frame()
	if !tester.HasText("No matching menus") || !tester.HasText("No matching settings") {
		t.Fatal("the retired Preview page appears in a settings search")
	}
	state.contentQuery = "Folders first"
	tester.Frame()
	if _, found := tester.AccessByRole(ui.RoleSwitch, "Folders first"); !found {
		t.Fatal("the File browsing controls are not searchable")
	}
}

func TestFileInformationOpeningFromEachExplorerLayout(t *testing.T) {
	for _, mode := range []string{"Details", "Grid", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			root := library.Root{ID: "root", Path: t.TempDir()}
			group := newFilePaneGroup("files", library.ViewState{RootID: root.ID, Directory: ".", Mode: mode})
			pane := group.first()
			entry := library.Entry{
				ID: 1, Name: "example.txt", RootID: root.ID, Relative: "example.txt",
				Type: library.FileType{Provider: "Unregistered"},
			}
			pane.rows = []library.Reference{{ID: entry.ID, Name: entry.Name}}
			pane.entries = map[int64]library.Entry{entry.ID: entry}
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
			d.pluginUI.settings.values.FileOpen = preferences.OpenInFileInformation
			tester := ui.NewTester(func(c *ui.Context) {
				width, _ := c.Size()
				d.results(c, pane, width)
			}, 660, 420)
			bounds, found := tester.Find(entry.Name)
			if !found {
				t.Fatal("the explorer did not display the file")
			}
			x, y := bounds.X+bounds.W/2, bounds.Y+bounds.H/2
			tester.ClickAt(x, y)
			if d.inspector {
				t.Fatal("a single click opened the file information panel")
			}
			tester.ClickAt(x, y)
			if !d.inspector || d.focused != pane {
				t.Fatal("double-click did not open the selected file in the information panel")
			}
		})
	}
}

func TestSettingsSearchFindsChineseLabelsInEnglish(t *testing.T) {
	entry := settingsSearchEntry{"layout", "setting.layout"}
	if !entry.matches(settingsSearchWords("默认文件布局")) {
		t.Fatal("the search did not match the Chinese label")
	}
	if entry.matches(settingsSearchWords("language")) {
		t.Fatal("the search matched an unrelated field")
	}
}

func TestFileTableAlignmentInBrowsingAndDisplay(t *testing.T) {
	const label = "File table alignment"
	desktop := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
		page: "files", values: preferences.DefaultDesktop(),
		collapsed: map[string]bool{"basic": true},
	}}}
	tester := ui.NewTester(desktop.pluginSettings, 980, 720)
	tester.SetLocale("en")
	row, hasRow := tester.Find("List row height")
	alignment, hasAlignment := tester.Find(label)
	icon, hasIcon := tester.Find("Icon size")
	if !hasRow || !hasAlignment || !hasIcon || row.Y >= icon.Y || icon.Y >= alignment.Y {
		t.Fatalf("unexpected Appearance field order: row %+v, alignment %+v, icon %+v", row, alignment, icon)
	}

	state := &desktop.pluginUI.settings
	state.page = "files"
	state.contentQuery = "文件表格对齐"
	tester.Frame()
	if !tester.HasText(label) {
		t.Fatal("the Chinese label did not find the alignment setting")
	}
	if err := tester.Click("Locate"); err != nil {
		t.Fatal(err)
	}
	if state.page != "files" || state.focusedField != "fileTableAlignment" {
		t.Fatalf("search located %q on %q", state.focusedField, state.page)
	}

	for _, locale := range []struct {
		tag, label string
		choices    []string
	}{
		{"en", label, []string{"Start", "Center", "End"}},
		{"zh-Hans", "文件表格对齐", []string{"靠左", "居中", "靠右"}},
	} {
		tester.SetLocale(locale.tag)
		button, ok := tester.AccessByRole(ui.RoleMenuButton, locale.label)
		if !ok {
			t.Fatalf("missing %s choice control", locale.tag)
		}
		bounds := button.Bounds
		tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		for _, choice := range locale.choices {
			if _, ok := tester.AccessByRole(ui.RoleMenuItemCheckBox, choice); !ok {
				t.Fatalf("missing %s choice %q: %v", locale.tag, choice, tester.Texts())
			}
		}
		tester.Key(0, ui.KeyEscape)
	}
}

func TestSettingsLocateRevealsFieldAndRestoresSearch(t *testing.T) {
	const query = "layout new file panes"
	desktop := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
		page: "files", contentQuery: query, values: preferences.DefaultDesktop(),
		collapsed: map[string]bool{"resources": true},
	}}}
	tester := ui.NewTester(desktop.pluginSettings, 980, 620)
	tester.Frame()
	if _, found := tester.Find("Default file layout"); !found {
		t.Fatal("search did not match the setting and its description")
	}
	tester.Click("Locate")
	tester.Frame()
	state := &desktop.pluginUI.settings
	if state.contentQuery != "" || state.returnQuery != query || state.focusedField != "layout" || state.collapsed["resources"] {
		t.Fatalf("unexpected settings location: %+v", state)
	}
	layout, layoutFound := tester.Find("Default file layout")
	next, nextFound := tester.Find("Open files on double click")
	if !layoutFound || !nextFound || layout.Y >= next.Y {
		t.Fatal("located field changed its original field order")
	}
	tester.Click("Back to results")
	tester.Frame()
	if state.contentQuery != query || state.returnQuery != "" || state.focusedField != "" {
		t.Fatalf("search did not resume: %+v", state)
	}
}
