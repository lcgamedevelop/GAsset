package desktop

import (
	"bytes"
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestWorkspaceActionsFollowRowHover(t *testing.T) {
	tester, desktop := workspaceHoverTester()
	var actions []ui.Rect
	for _, node := range tester.AccessAll() {
		if node.Name == "Workspace actions" && !node.Offscreen {
			actions = append(actions, node.Bounds)
		}
	}
	if len(actions) != 2 {
		t.Fatalf("workspace action controls: %v", actions)
	}
	crop := func(frame *image.RGBA, rect ui.Rect) []byte {
		region := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H))
		output := image.NewRGBA(region.Sub(region.Min))
		for y := range region.Dy() {
			for x := range region.Dx() {
				output.SetRGBA(x, y, frame.RGBAAt(region.Min.X+x, region.Min.Y+y))
			}
		}
		return output.Pix
	}
	first, second := actions[0], actions[1]
	open, ok := tester.Access("Alpha")
	if !ok || first.X < open.Bounds.X || first.X+first.W > open.Bounds.X+open.Bounds.W ||
		first.Y < open.Bounds.Y || first.Y+first.H > open.Bounds.Y+open.Bounds.H {
		t.Fatalf("the menu is outside its workspace button: %v, workspace %v", first, open.Bounds)
	}
	idle := tester.Image()
	name, ok := tester.Find("Alpha")
	if !ok {
		t.Fatal("workspace label is missing")
	}
	tester.Move(name.X+2, name.Y+name.H/2)
	hover := tester.Image()
	if bytes.Equal(crop(idle, first), crop(hover, first)) ||
		!bytes.Equal(crop(idle, second), crop(hover, second)) {
		t.Fatal("hover should reveal the actions for only the workspace under the pointer")
	}
	if current, _ := tester.Find("Alpha"); current != name {
		t.Fatalf("hover shifted the workspace label: %v -> %v", name, current)
	}
	tester.Move(4, 8)
	if !bytes.Equal(crop(idle, first), crop(tester.Image(), first)) {
		t.Fatal("the workspace actions stayed visible after the pointer left")
	}
	x, y := first.X+first.W/2, first.Y+first.H/2
	tester.Move(x, y)
	tester.Press(x, y)
	tester.Release(x, y)
	if err := tester.Click("Rename workspace"); err != nil || desktop.renameTarget != "alpha" {
		t.Fatalf("the workspace menu could not be used: %v", err)
	}
}

func workspaceHoverTester() (*ui.Tester, *Desktop) {
	desktop := &Desktop{
		settings: library.Settings{Active: "beta", Workspaces: []library.Workspace{
			{ID: "alpha", Name: "Alpha"},
			{ID: "beta", Name: "Beta"},
		}},
		pluginUI: pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
	}
	tester := ui.NewTester(func(c *ui.Context) { desktop.workspaceList(c, 232-sidebarPadding-sidebarEndPadding, 32) }, 232, 132)
	tester.SetDark(true)
	tester.SetLocale("en")
	return tester, desktop
}

func TestWorkspaceSidebarRestoresFilesAndResize(t *testing.T) {
	const originalWidth = 224
	workspace := library.Workspace{ID: "work", Name: "Assets"}
	place := library.ViewState{RootID: "root", Directory: "design", Mode: "Details"}
	group := newFilePaneGroup(workspace.ID, place)
	pane := group.first()
	entry := library.Entry{ID: 1, Name: "Scene.txt", RootID: place.RootID, Relative: "design/Scene.txt"}
	pane.rows, pane.entries = []library.Reference{entry.Reference()}, map[int64]library.Entry{entry.ID: entry}
	pane.selected = 0
	d := &Desktop{
		settings:     library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}},
		sidebarWidth: originalWidth,
		filePanes:    map[string]*filePaneGroup{workspace.ID: group},
		paneWrites: &paneLayoutWriter{
			pending: make(map[string]workspaceViewUpdate),
			wake:    make(chan struct{}, 1),
		},
		pluginUI: pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
	}
	tester := ui.NewTester(d.view, 800, 560)
	tester.SetLocale("en")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	if tester.HasText("Drop a local folder here") {
		t.Fatal("the expanded sidebar shows the workspace drop hint")
	}
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	toolbar := func() ui.Rect {
		t.Helper()
		control, ok := tester.AccessByRole(ui.RoleToolbar, "Files")
		if !ok {
			t.Fatal("the active Files toolbar is missing")
		}
		return control.Bounds
	}
	expanded := toolbar()
	collapse, found := tester.Find("Collapse Sidebar")
	if !found || collapse.X+collapse.W > originalWidth || collapse.Y > 4 {
		t.Fatalf("collapse button is outside the Plugins header: %+v", collapse)
	}
	click("Collapse Sidebar")
	if !d.sidebarCollapsed || tester.HasText("Plugins") {
		t.Fatal("collapsing did not hide navigation")
	}
	for _, node := range tester.AccessAll() {
		if node.Offscreen {
			continue
		}
		if node.Role == ui.RoleSplitter && node.Bounds.H > node.Bounds.W {
			t.Fatal("the collapsed sidebar still exposes its width splitter")
		}
	}
	if collapsed := toolbar(); collapsed.X != sidebarRailWidth+paneDividerWidth+sidebarDividerGripInset+workspaceInset || collapsed.W <= expanded.W ||
		d.browser() != pane || pane.place != place || pane.selected != 0 {
		t.Fatalf("collapse changed the active file state or failed to expand its space: %+v", collapsed)
	}
	tester.SetSize(900, 560)
	if got := d.sidebarWidth; got != originalWidth || len(d.paneWrites.pending) != 0 {
		t.Fatalf("collapse or window resize overwrote the saved width: %g", got)
	}
	click("Expand Sidebar")
	if d.sidebarCollapsed || d.sidebarSize != originalWidth || toolbar().X != expanded.X {
		t.Fatal("expanding did not restore the original width")
	}
	tester.Key(0, ui.KeySpace)
	if !d.sidebarCollapsed || !tester.Focused("Expand Sidebar") {
		t.Fatal("Space did not collapse the sidebar and keep focus on the toggle")
	}
	tester.Key(0, ui.KeyEnter)
	if d.sidebarCollapsed || !tester.Focused("Collapse Sidebar") {
		t.Fatal("Enter did not restore the sidebar and keep focus on the toggle")
	}
	for _, offset := range []float32{-2, 2} {
		before := d.sidebarSize
		x := before + offset
		tester.Press(x, 180)
		tester.Move(x+24, 180)
		tester.Release(x+24, 180)
		if d.sidebarSize <= before {
			t.Fatalf("divider did not resize when dragged from %g px", offset)
		}
	}
	before := d.sidebarSize
	tester.Key(0, ui.KeyRight)
	if d.sidebarSize <= before || d.sidebarWidth != d.sidebarSize {
		t.Fatal("divider did not resize and save the width from the keyboard")
	}
	click("Collapse Sidebar")
	click("Settings")
	if !d.pluginUI.show {
		t.Fatal("the collapsed sidebar did not open Settings")
	}
	tester.Key(0, ui.KeyEscape)
	if d.pluginUI.show || !d.sidebarCollapsed {
		t.Fatal("returning from Settings lost the collapsed state")
	}
	tester.SetLocale("zh-Hans")
	click("展开侧栏")
	if tester.HasText("拖入本机文件夹，添加工作区") {
		t.Fatal("the expanded sidebar shows the localized workspace drop hint")
	}
	if _, found := tester.Find("收起侧栏"); !found {
		t.Fatal("the expanded sidebar toggle has no localized name")
	}
	const preferred = 700
	d.sidebarWidth = preferred
	tester.SetSize(800, 560)
	if d.sidebarSize >= preferred || d.sidebarWidth != preferred {
		t.Fatal("the window limit overwrote the expanded preference")
	}
	tester.SetSize(900, 560)
	if d.sidebarSize != preferred {
		t.Fatal("the saved width was not restored when the window grew")
	}
}

func TestSidebarWidthFollowsWindowAcrossWorkspaceChanges(t *testing.T) {
	newWindow := func(width float32) *Desktop {
		workspaces := []library.Workspace{{ID: "first", Name: "First"}, {ID: "second", Name: "Second"}}
		place := library.ViewState{RootID: "root", Mode: "Details"}
		return &Desktop{
			settings: library.Settings{Active: "first", Workspaces: workspaces},
			presentations: map[string]library.WorkspacePresentation{
				"first": {SidebarWidth: 182}, "second": {SidebarWidth: 344},
			},
			filePanes: map[string]*filePaneGroup{
				"first": newFilePaneGroup("first", place), "second": newFilePaneGroup("second", place),
			},
			sidebarWidth: width,
			pluginUI:     pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
		}
	}
	desktop := newWindow(224)
	tester := ui.NewTester(desktop.view, 1000, 600)
	tester.SetLocale("en")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	other := newWindow(251)
	otherTester := ui.NewTester(other.view, 1000, 600)

	boundary := func() (float32, float32) {
		t.Helper()
		toolbar, ok := tester.AccessByRole(ui.RoleToolbar, "Files")
		if !ok {
			t.Fatal("the Files content is missing")
		}
		for _, node := range tester.AccessAll() {
			if node.Role == ui.RoleSplitter && node.Bounds.H > node.Bounds.W && !node.Offscreen {
				return node.Bounds.X, toolbar.Bounds.X
			}
		}
		t.Fatal("the sidebar width divider is missing")
		return 0, 0
	}
	resize := func(delta float32) {
		t.Helper()
		before := desktop.sidebarSize
		x := before + 1
		tester.Press(x, 167)
		tester.Move(x+delta, 167)
		tester.Release(x+delta, 167)
		if desktop.sidebarWidth <= before || desktop.sidebarSize != desktop.sidebarWidth {
			t.Fatal("dragging the divider did not update the window preference")
		}
	}
	for _, delta := range []float32{35, 27} {
		resize(delta)
		width := desktop.sidebarWidth
		divider, content := boundary()
		for _, id := range []string{"second", "first"} {
			desktop.settings.Active = id
			tester.Frame()
			movedDivider, movedContent := boundary()
			if desktop.sidebarSize != width || movedDivider != divider || movedContent != content {
				t.Fatalf("switch to %s changed sidebar %g or boundary %g/%g", id, width, divider, content)
			}
		}
	}
	width := desktop.sidebarWidth
	divider, content := boundary()
	clickSidebarButton(t, tester, "Collapse Sidebar")
	desktop.settings.Active = "second"
	tester.Frame()
	if desktop.sidebarSize != sidebarRailWidth || desktop.sidebarWidth != width {
		t.Fatal("the collapsed workspace switch changed the preferred width")
	}
	clickSidebarButton(t, tester, "Expand Sidebar")
	movedDivider, movedContent := boundary()
	if desktop.sidebarSize != width || movedDivider != divider || movedContent != content {
		t.Fatal("expanding after the switch changed the original divider or content edge")
	}
	otherTester.Frame()
	if other.sidebarWidth != 251 || other.sidebarSize != 251 {
		t.Fatal("changing one window resized another window's sidebar")
	}
}

func TestCompactSidebarPlacesPluginsWorkspacesAndSettings(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	active := library.Workspace{ID: "active", Name: "设计工作区"}
	workspaces := []library.Workspace{{ID: "audio", Name: "Audio"}, {ID: "assets", Name: "Assets"}}
	for i := 0; i < 12; i++ {
		workspaces = append(workspaces, library.Workspace{ID: fmt.Sprintf("workspace-%d", i), Name: fmt.Sprintf("Library %d", i)})
	}
	workspaces = append(workspaces, active)
	d := &Desktop{
		settings:         library.Settings{Active: active.ID, Workspaces: workspaces},
		providers:        providers,
		session:          &library.Session{Context: t.Context(), Workspace: active},
		filePanes:        map[string]*filePaneGroup{active.ID: newFilePaneGroup(active.ID, library.ViewState{Mode: "Details"})},
		sidebarCollapsed: true,
		pluginUI:         pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
		preview:          previewState{bridge: &documents.Bridge{}},
	}
	tester := ui.NewTester(d.view, 800, 560)
	tester.SetLocale("en")
	findButton := func(label string) ui.AccessInfo {
		t.Helper()
		button, ok := tester.AccessByRole(ui.RoleButton, label)
		if !ok || button.Offscreen || button.Bounds.X+button.Bounds.W > sidebarRailWidth {
			t.Fatalf("%q is missing from the compact sidebar: %+v", label, button)
		}
		return button
	}
	expand := findButton("Expand Sidebar")
	git := findButton("Version Control")
	current := findButton(active.Name)
	settings := findButton("Settings")
	color := nativePalette(preferences.DefaultPalette(false)).selected
	pixel := tester.Image().RGBAAt(int(current.Bounds.X)+4, int(current.Bounds.Y+current.Bounds.H/2))
	highlighted := pixel.R == color.R && pixel.G == color.G && pixel.B == color.B
	if !(expand.Bounds.Y < git.Bounds.Y && git.Bounds.Y < current.Bounds.Y && current.Bounds.Y < settings.Bounds.Y) ||
		settings.Bounds.Y < 526 || !highlighted || !tester.HasText("设") {
		t.Fatalf("incorrect compact sidebar layout: expand %+v, Git %+v, workspace %+v, Settings %+v, highlighted=%v, initial=%v",
			expand.Bounds, git.Bounds, current.Bounds, settings.Bounds, highlighted, tester.HasText("设"))
	}
	for _, feature := range []struct{ label, id string }{{"UI Preview", "artboards"}, {"Files", "files"}} {
		bounds := findButton(feature.label).Bounds
		tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		if d.shellPage != feature.id || !d.sidebarCollapsed {
			t.Fatalf("%s did not open directly from the compact sidebar", feature.label)
		}
	}
	tester.Scroll(16, current.Bounds.Y+10, 0, -1000)
	_ = findButton("Audio")
	_ = findButton("Assets")
	if !tester.HasText("A") || findButton("Settings").Bounds != settings.Bounds {
		t.Fatal("scrolling duplicate workspace initials moved the Settings button")
	}
	d.workspaceChange = make(chan struct{})
	tester.Frame()
	if !findButton("Audio").Disabled {
		t.Fatal("the compact sidebar did not respect a pending workspace switch")
	}
}

func TestWorkspaceSidebarKeepsEmbeddedDocumentInput(t *testing.T) {
	web := new(mygo.WebView)
	d := &Desktop{
		pluginUI: pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
		preview: previewState{
			full: true, ready: true, renderer: "mermaid", web: web, bridge: &documents.Bridge{},
			entry:    library.Entry{Name: "design.mmd", Relative: "design.mmd", Type: library.FileType{ID: "class"}},
			body:     "classDiagram\n  class Asset",
			returnTo: returnToFiles, diagramScale: 1.5, diagramFitScale: 1,
		},
	}
	tester := ui.NewTester(d.view, 800, 560)
	tester.SetLocale("en")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	assertWebInput := func(workspaceStart float32) {
		t.Helper()
		if tester.WebViewAt(workspaceStart+9, 240) != web || tester.WebViewAt(680, 240) != web ||
			d.preview.diagramScale != 1.5 || !tester.HasText("Back to Files") {
			t.Fatal("sidebar layout changed the document state or blocked WebView input")
		}
	}
	tester.Frame()
	assertWebInput(d.sidebarSize + paneDividerWidth + sidebarDividerGripInset)
	if err := tester.Click("Collapse Sidebar"); err != nil {
		t.Fatal(err)
	}
	assertWebInput(sidebarRailWidth + paneDividerWidth + sidebarDividerGripInset)
	if err := tester.Click("Expand Sidebar"); err != nil {
		t.Fatal(err)
	}
	assertWebInput(d.sidebarSize + paneDividerWidth + sidebarDividerGripInset)
}

func TestWorkspaceSidebarAnimatesWidthAtFixedNavigationAnchors(t *testing.T) {
	const normalWidth = 204
	d, tester := sidebarLayoutTester(t, normalWidth, 13)
	web := new(mygo.WebView)
	d.preview = previewState{
		full: true, ready: true, renderer: "mermaid", web: web, bridge: &documents.Bridge{},
		entry: library.Entry{Name: "design.mmd", Relative: "design.mmd", Type: library.FileType{ID: "class"}},
		body:  "classDiagram\n  class Asset", returnTo: returnToFiles, diagramScale: 1.5, diagramFitScale: 1,
	}
	tester.Frame()
	anchors := make(map[string]ui.Rect)
	for _, label := range []string{"Files", "UI Preview", "Class Diagrams", "Mind Maps", "Version Control", d.settings.Workspaces[0].Name, "Settings"} {
		anchors[label] = sidebarButtonBounds(t, tester, label)
	}
	expanded := tester.Image()
	checkFrame := func(direction string) *image.RGBA {
		t.Helper()
		toggle := sidebarButtonBounds(t, tester, direction)
		if right := toggle.X + toggle.W + sidebarPadding; right != d.sidebarSize {
			t.Fatalf("toggle edge %g differs from displayed width %g", right, d.sidebarSize)
		}
		webStart := d.sidebarSize + paneDividerWidth + sidebarDividerGripInset + 6
		if tester.WebViewAt(webStart-1, 250) != nil || tester.WebViewAt(webStart+1, 250) != web {
			t.Fatalf("embedded workspace did not follow the sampled sidebar edge %g", d.sidebarSize)
		}
		frame := tester.Image()
		for label, before := range anchors {
			now := sidebarButtonBounds(t, tester, label)
			if now.X != before.X || now.Y != before.Y || now.H != before.H {
				t.Fatalf("%q leading anchor changed: %v -> %v", label, before, now)
			}
			x, y := int(now.X)+6, int(now.Y+(now.H-16)/2)
			region := image.Rect(x, y, x+16, y+16)
			if !sameSidebarPixels(expanded, frame, region) {
				t.Fatalf("%q icon pixels changed at %g", label, d.sidebarSize)
			}
		}
		return frame
	}
	clickSidebarButton(t, tester, "Collapse Sidebar")
	if d.sidebarSize != normalWidth {
		t.Fatalf("collapse jumped on the first frame: %g", d.sidebarSize)
	}
	tester.Advance(65 * time.Millisecond)
	tester.Frame()
	middle := d.sidebarSize
	if middle <= sidebarRailWidth+18 || middle >= normalWidth-18 {
		t.Fatalf("collapse did not sample an intermediate width: %g", middle)
	}
	frame := checkFrame("Expand Sidebar")
	class := anchors["Class Diagrams"]
	y := int(class.Y)
	leadingCaption := image.Rect(32, y+5, int(middle)-10, y+26)
	if leadingCaption.Empty() || !sameSidebarPixels(expanded, frame, leadingCaption) {
		t.Fatal("the caption moved or was hidden before the clip reached its leading text")
	}
	if sameSidebarPixels(expanded, frame, image.Rect(int(middle), y+5, 165, y+26)) {
		t.Fatal("the trailing caption pixels were not clipped")
	}
	if !tester.Focused("Expand Sidebar") {
		t.Fatal("the toggle lost keyboard focus while moving")
	}
	divider := sidebarSectionDivider(t, tester)
	tester.Press(16, divider.Y)
	tester.Move(16, divider.Y+18)
	tester.Release(16, divider.Y+18)
	if got := sidebarSectionDivider(t, tester).Y; got <= divider.Y+10 || d.sidebarSize != middle {
		t.Fatalf("the section divider could not move independently during animation: y=%g width=%g", got, d.sidebarSize)
	}
	clickSidebarButton(t, tester, "Expand Sidebar")
	if d.sidebarSize != middle {
		t.Fatalf("reverse jumped from %g to %g", middle, d.sidebarSize)
	}
	tester.Advance(50 * time.Millisecond)
	if d.sidebarSize <= middle || d.sidebarSize >= normalWidth {
		t.Fatalf("reverse did not animate toward Normal: %g", d.sidebarSize)
	}
	tester.Advance(sidebarToggleDuration)
	if d.sidebarSize != normalWidth || !tester.Focused("Collapse Sidebar") || d.preview.diagramScale != 1.5 {
		t.Fatal("the reverse lost width, focus, or the open document state")
	}
}

func TestWorkspaceSidebarSharesSectionDividerScrollAndMenus(t *testing.T) {
	d, tester := sidebarLayoutTester(t, 96, 22)
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	settings := sidebarButtonBounds(t, tester, "Settings")
	terminal := sidebarButtonBounds(t, tester, "Show Terminal")
	host, ok := tester.AccessByRole(ui.RoleMenuButton, "Local")
	if !ok || settings.Y != terminal.Y || settings.Y != host.Bounds.Y ||
		settings.X+settings.W > terminal.X || terminal.X+terminal.W > host.Bounds.X || host.Bounds.X+host.Bounds.W > d.sidebarSize {
		t.Fatalf("the footer controls do not fit one row at the minimum width: %v, %v, %v", settings, terminal, host.Bounds)
	}
	drag := func(delta float32) float32 {
		t.Helper()
		before := sidebarSectionDivider(t, tester)
		tester.Press(16, before.Y)
		tester.Move(16, before.Y+delta)
		tester.Release(16, before.Y+delta)
		after := sidebarSectionDivider(t, tester).Y
		if after == before.Y {
			t.Fatal("the section divider did not move")
		}
		return after
	}
	normalY := drag(20)
	clickSidebarButton(t, tester, "Collapse Sidebar")
	if d.sidebarSize != sidebarRailWidth || sidebarSectionDivider(t, tester).Y != normalY ||
		sidebarButtonBounds(t, tester, "Settings") != settings {
		t.Fatal("collapsing changed section height or Settings bounds")
	}
	for _, label := range []string{"Show Terminal", "Local", "Workspace actions"} {
		if _, ok := tester.Access(label); ok {
			t.Fatalf("%q is still available in the collapsed sidebar", label)
		}
	}
	collapsedY := drag(-110)
	tester.Key(0, ui.KeyUp)
	keyY := sidebarSectionDivider(t, tester).Y
	if keyY >= collapsedY {
		t.Fatal("the collapsed section divider did not respond to the arrow key")
	}
	sidebarButtonBounds(t, tester, "Files")
	sidebarButtonBounds(t, tester, "Add workspace")
	selected := d.settings.Workspaces[0].Name
	clickSidebarButton(t, tester, selected)
	for _, key := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{{ui.Shift, ui.KeyF10}, {0, ui.KeyContextMenu}} {
		tester.Key(key.mods, key.key)
		if !tester.HasText("Rename workspace") {
			t.Fatal("the focused workspace row did not open its keyboard menu")
		}
		tester.CloseMenu()
	}
	if err := tester.RightClick(selected); err != nil || !tester.HasText("Rename workspace") {
		t.Fatalf("the collapsed workspace row did not open its context menu: %v", err)
	}
	tester.CloseMenu()
	tester.Scroll(16, 75, 0, 1000)
	tester.Scroll(16, keyY+85, 0, 1000)
	pluginOffset, workspaceOffset := d.sidebarPluginScroll.Y, d.sidebarWorkspaceScroll.Y
	if pluginOffset <= 0 || workspaceOffset <= 0 {
		t.Fatalf("the two sections did not scroll independently: %g, %g", pluginOffset, workspaceOffset)
	}
	clickSidebarButton(t, tester, "Expand Sidebar")
	if sidebarSectionDivider(t, tester).Y != keyY || d.sidebarPluginScroll.Y != pluginOffset ||
		d.sidebarWorkspaceScroll.Y != workspaceOffset {
		t.Fatal("expanding reset a shared section height or scroll offset")
	}
	clickSidebarButton(t, tester, "Settings")
	tester.Key(0, ui.KeyEscape)
	if d.pluginUI.show || !tester.Focused("Settings") || sidebarSectionDivider(t, tester).Y != keyY ||
		d.sidebarPluginScroll.Y != pluginOffset || d.sidebarWorkspaceScroll.Y != workspaceOffset {
		t.Fatal("returning from Settings lost sidebar height, focus, or scroll offsets")
	}
}

func sidebarLayoutTester(t *testing.T, width float32, fontSize int) (*Desktop, *ui.Tester) {
	t.Helper()
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	workspace := library.Workspace{ID: "assets", Name: "Assets and Source Projects"}
	workspaces := []library.Workspace{workspace}
	for i := range 12 {
		workspaces = append(workspaces, library.Workspace{ID: fmt.Sprintf("workspace-%d", i), Name: fmt.Sprintf("Library %d", i)})
	}
	settings := preferences.DefaultDesktop()
	settings.FontSize = fontSize
	d := &Desktop{
		settings:     library.Settings{Active: workspace.ID, Workspaces: workspaces},
		sidebarWidth: width,
		providers:    providers,
		session:      &library.Session{Context: t.Context(), Workspace: workspace},
		pluginUI:     pluginState{settings: settingsState{values: settings}},
	}
	tester := ui.NewTesterWith(d.view, 800, 560, ui.TesterOptions{Dark: true})
	tester.SetLocale("en")
	return d, tester
}

func sidebarButtonBounds(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	button, ok := tester.AccessByRole(ui.RoleButton, label)
	if !ok || button.Offscreen {
		t.Fatalf("missing sidebar button %q: %+v", label, button)
	}
	return button.Bounds
}

func clickSidebarButton(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
}

func sidebarSectionDivider(t *testing.T, tester *ui.Tester) ui.Rect {
	t.Helper()
	for _, node := range tester.AccessAll() {
		if node.Role == ui.RoleSplitter && node.Bounds.W > node.Bounds.H && node.Bounds.X == 0 && !node.Offscreen {
			return node.Bounds
		}
	}
	t.Fatal("missing sidebar section divider")
	return ui.Rect{}
}

func sameSidebarPixels(a, b *image.RGBA, region image.Rectangle) bool {
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}
