package desktop

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

//go:embed locales/settings-*.json
var settingsLocaleFiles embed.FS

var settingsLabels = loadSettingsLabels()

func loadSettingsLabels() map[string]map[string]string {
	catalogs := make(map[string]map[string]string)
	for _, tag := range []string{"en", "zh-Hans"} {
		data, err := settingsLocaleFiles.ReadFile("locales/settings-" + tag + ".json")
		if err != nil {
			panic(err)
		}
		var labels map[string]string
		if err := json.Unmarshal(data, &labels); err != nil {
			panic(err)
		}
		catalogs[tag] = labels
	}
	return catalogs
}

func settingsLabel(c *ui.Context, key string) string {
	return settingsLabelFor(c.Locale(), key)
}

func settingsLabelFor(locale, key string) string {
	tag := "en"
	if strings.HasPrefix(locale, "zh") {
		tag = "zh-Hans"
	}
	if label := settingsLabels[tag][key]; label != "" {
		return label
	}
	if strings.HasPrefix(key, "drag.") || strings.HasPrefix(key, "setting.internalDrop") {
		return surfaceLabel(tag, "gasset.app."+key)
	}
	if strings.HasPrefix(key, "option.number_") {
		return surfaceLabel(tag, "gasset.app."+key)
	}
	if key == "setting.conflict" || key == "setting.conflict.hint" || strings.HasPrefix(key, "option.") {
		return surfaceLabel(tag, "gasset.explorer."+key)
	}
	if value := surfaceLabel(tag, "gasset.app."+key); value != "gasset.app."+key {
		return value
	}
	return settingsLabels["en"][key]
}

type settingsState struct {
	values          preferences.Desktop
	page            string
	menuQuery       string
	contentQuery    string
	returnQuery     string
	focusedField    string
	locatePending   bool
	focusNavigation bool
	collapsed       map[string]bool
	searchCollapsed map[string]bool
	scroll          ui.ScrollState
	busy            bool
	writeDone       chan struct{}
	resetConfirm    bool
	resetPage       string
	resetErr        error
	shortcutEdit    shortcutEditor
	pendingSizes    *fileViewSizes
	unityDraft      *unitySettingsDraft
	thumbnailDraft  *commonThumbnailDraft
	historyDrafts   map[string]*documentHistorySettingsDraft
	err             error
}

type settingsGroup struct {
	id, label string
	pages     []string
}

var settingsGroups = []settingsGroup{
	{"basic", "settings.group.basic", []string{"general", "appearance", "icons", "shortcuts"}},
	{"resources", "settings.group.resources", []string{"files", "file_actions", "workspaces", "ignored"}},
	{"documents", "settings.group.documents", []string{"history", "thumbnails"}},
	{"connections", "settings.group.connections", []string{"remote_client", "remote_host", "automation", "terminal"}},
	{"maintenance", "settings.group.maintenance", []string{"cache", "tasks"}},
	{"plugins", "settings.plugins", []string{"plugin_overview"}},
}

var (
	settingsCloseIcon      = outlineIcon(`<path d="m6 6 12 12M6 18 18 6"/>`)
	settingsReloadIcon     = outlineIcon(`<path d="M20 10a8 8 0 0 0-14-5L3 8m0-5v5h5M4 14a8 8 0 0 0 14 5l3-3m0 5v-5h-5"/>`)
	settingsExpandedIcon   = outlineIcon(`<path d="m6 9 6 6 6-6"/>`)
	settingsCollapsedIcon  = outlineIcon(`<path d="m9 6 6 6-6 6"/>`)
	settingsGeneralIcon    = outlineIcon(`<path d="M4 6h16M4 12h16M4 18h16M9 4v4m6 2v4m-7 2v4"/>`)
	settingsLanguageIcon   = outlineIcon(`<circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/>`)
	settingsAppearanceIcon = outlineIcon(`<path d="M12 21a9 9 0 1 1 9-9c0 2-1 3-3 3h-2a2 2 0 0 0-2 2c0 1 1 1 1 2 0 1-1 2-3 2Z"/><circle cx="7" cy="12" r=".5"/><circle cx="9" cy="7.5" r=".5"/><circle cx="14" cy="7" r=".5"/><circle cx="17.5" cy="10" r=".5"/>`)
	settingsShortcutIcon   = outlineIcon(`<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 9h1m4 0h1m4 0h1M6 13h1m4 0h1m4 0h1M7 16h10"/>`)
	settingsChoiceIcon     = outlineIcon(`<path d="m7 9 5-5 5 5m-10 6 5 5 5-5"/>`)
	settingsTasksIcon      = outlineIcon(`<path d="M2 12h4l3-8 4 16 3-8h6"/>`)
)

func (d *Desktop) initializeSettings() {
	mygo.App.SetLanguages("en", "zh-Hans")
	value, err := d.runtime.DesktopSettings.Snapshot()
	d.pluginUI.settings = settingsState{
		values:    value,
		page:      "general",
		collapsed: make(map[string]bool),
		err:       err,
	}
	d.applySettings(value)
}

func (d *Desktop) applySettings(value preferences.Desktop) {
	previousTerminal := d.pluginUI.settings.values.Terminal
	previousShortcuts := d.pluginUI.settings.values.Shortcuts
	visibilityChanged := d.pluginUI.settings.values.ShowHidden != value.ShowHidden
	d.pluginUI.settings.values = value
	if previousShortcuts != value.Shortcuts && d.preview.bridge != nil {
		if err := d.preview.bridge.ApplyShortcuts(d.preview.revision, d.previewWebShortcuts()); err != nil {
			d.report(err)
		}
	}
	if previousTerminal.Position != value.Terminal.Position {
		d.terminal.position = ""
	}
	if previousTerminal != value.Terminal {
		for _, session := range d.terminal.sessions {
			if session.term != nil {
				applyTerminalAppearance(session.term, previousTerminal, value.Terminal)
			}
		}
	}
	if visibilityChanged {
		for _, group := range d.filePanes {
			for _, pane := range group.browsers {
				pane.pathNav.clear()
				d.refreshPane(pane)
			}
		}
	}
	mygo.Theme.SetSource(mygo.ThemeSource(value.Theme))
	if mygo.App.ChosenLocale() != value.Language {
		mygo.App.SetLocale(value.Language)
	}
}

func (d *Desktop) updateSettings(before, value preferences.Desktop) {
	if before != value {
		d.saveSettings(preferences.DesktopChanges(before, value))
	}
}

func (d *Desktop) saveSettings(patch preferences.DesktopPatch) {
	state := &d.pluginUI.settings
	if d.closing || state.busy || state.err != nil {
		return
	}
	state.busy = true
	done := make(chan struct{})
	state.writeDone = done
	go func() {
		defer close(done)
		_, err := d.runtime.DesktopSettings.Configure(d.context, patch)
		d.window.Update(func() {
			state.busy = false
			state.err = err
			state.writeDone = nil
			if d.closing {
				return
			}
			if err != nil {
				state.pendingSizes = nil
			} else {
				state.completeFileSizeSave(patch)
				d.reloadSettings()
				d.savePendingFileSizes()
			}
		})
	}()
}

func (d *Desktop) reloadSettings() {
	if d.closing {
		return
	}
	value, err := d.runtime.DesktopSettings.Snapshot()
	state := &d.pluginUI.settings
	state.err = err
	if err == nil && value != state.values {
		d.applySettings(value)
	}
}

func (d *Desktop) selectSettingsPage(id string) {
	d.navigateSettingsPage(id, nil)
}

func (d *Desktop) openSettings() {
	state := &d.pluginUI.settings
	if state.page == "" {
		state.page = "general"
	}
	state.focusNavigation = true

	d.pluginUI.show = true
}

func (d *Desktop) navigateSettingsPage(id string, selected func()) {
	d.leavePaletteEditor(func() {
		state := &d.pluginUI.settings
		if strings.TrimSpace(state.contentQuery) != "" {
			state.returnQuery = state.contentQuery
		}
		if state.page != id || state.contentQuery != "" || state.focusedField != "" {
			state.scroll.Y = 0
		}
		state.page, state.contentQuery, state.focusedField = id, "", ""
		state.locatePending = false
		d.ignoreEditor.workspace = ""
		if selected != nil {
			selected()
		}
	})
}

func (d *Desktop) closeSettings() {
	d.leavePaletteEditor(func() {
		state := &d.pluginUI.settings
		d.ignoreEditor.workspace = ""
		state.menuQuery, state.contentQuery, state.returnQuery, state.focusedField = "", "", "", ""
		state.searchCollapsed, state.resetConfirm, state.shortcutEdit.open = nil, false, false
		state.resetErr = nil
		state.scroll.Y = 0
		state.locatePending = false
		d.pluginUI.show = false
		d.refreshActiveArtboardTheme()
	})
}

func (d *Desktop) pluginSettings(c *ui.Context) {
	state := &d.pluginUI.settings
	if !state.shortcutEdit.open {
		c.OnWindowShortcut(0, ui.KeyEscape, d.closeSettings)
	}
	controlHeight := max(28, c.Theme().FontSize+10)
	headerHeight := max(48, controlHeight+16)
	ui.Row(c.Key("settings")).Fill().Clip().Children(func() {
		d.settingsSidebar(c.Key("settings-navigation"), headerHeight)
		ui.Column(c.Key("settings-content")).Grow(1).MinWidth(0).FillHeight().Padding(0, settingsContentInset).Clip().Children(func() {
			d.settingsToolbar(c.Key("settings-header"), headerHeight, controlHeight)
			if state.err != nil {
				ui.Text(c, state.err.Error()).MinWidth(0).Wrap()
			}
			if state.resetErr != nil {
				ui.Text(c, shortcutProblem(c, state.resetErr)).MinWidth(0).Wrap().TextColor(c.Theme().Danger)
			}
			if d.palettes.editor != nil {
				ui.Scroll(c.Key("theme-editor-scroll")).FillWidth().MinWidth(0).Grow(1).
					Padding(0, settingsContentGutter, 0, 0).Children(func() { d.paletteEditor(c) })
				d.paletteEditorFooter(c)
				return
			}
			ui.Scroll(c.Key("settings-contents")).TrackScroll(&state.scroll).FillWidth().MinWidth(0).Grow(1).
				Padding(0, settingsContentGutter, 0, 0).Children(func() {
				if strings.TrimSpace(state.contentQuery) != "" {
					d.settingsResults(c.Key("results"))
					return
				}
				d.renderSettingsSelection(c, state.page)
			})
		})
	})
	d.paletteDialogs(c)
	d.shortcutEditorDialog(c)
	if state.resetConfirm {
		label := settingsLabel(c, "settings.reset_all")
		target := d.currentSettingsPath(c.Locale(), state.resetPage)
		hint := fmt.Sprintf(settingsLabel(c, "settings.reset_scope_hint"), target)
		if ui.AlertDialog(c, &state.resetConfirm, label, hint, settingsLabel(c, "cancel"), label) == 1 {
			d.runSettingsReset(d.settingsResetScope(state.resetPage))
		}
	}
}

func (d *Desktop) settingsSidebar(c *ui.Context, headerHeight float32) {
	state := &d.pluginUI.settings
	var rows []ui.Element
	ui.Column(c).Width(settingsNavigationWidth(c)).Shrink(0).FillHeight().Padding(0, 8).Clip().Background(paletteColors(c).sidebar).Children(func() {
		backLabel := "settings.back"
		if !d.featureAvailable("files") || d.shellPage == workspaceOverviewPage ||
			d.remote.views[d.remote.active].feature == workspaceOverviewPage {
			backLabel = "settings.back_to_workspace"
		}
		back := d.iconRow(c.Key("settings-back"), settingsLabel(c, backLabel), "back", false, true).
			FillWidth().MinWidth(0).Clip().Height(headerHeight).Shrink(0).OnClick(d.closeSettings)
		if state.focusNavigation {
			back.Focus()
			state.focusNavigation = false
		}
		settingsHeaderDivider(c)
		ui.Column(c).Padding(8, 0).Gap(8).FillWidth().Children(func() {
			label := settingsLabel(c, "settings.search_menus")
			ui.SearchField(c.Key("menu-search"), &state.menuQuery).Label(label).Placeholder(label).
				FillWidth().MinWidth(0).Clip().Height(max(28, c.Theme().FontSize+12)).OnChange(func() { state.searchCollapsed = nil }).
				OnShortcut(0, ui.KeyDown, func() {
					if len(rows) > 0 {
						rows[0].Focus()
					}
				})
		})
		ui.Scroll(c.Key("settings-groups")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			words := settingsSearchWords(state.menuQuery)
			results := 0
			for _, group := range settingsGroups {
				if d.settingsGroup(c.Key(group.id), group, words, &rows) {
					results++
				}
			}
			if results == 0 {
				ui.Text(c, settingsLabel(c, "settings.no_menus")).MinWidth(0).Wrap().TextColor(c.Theme().TextMuted)
			}
		})
	})
}

func (d *Desktop) settingsGroup(c *ui.Context, group settingsGroup, words []string, rows *[]ui.Element) bool {
	state := &d.pluginUI.settings
	pages := d.settingsPages(group)
	searching := len(words) != 0
	collapsed := state.collapsed[group.id]
	if searching {
		collapsed = state.searchCollapsed[group.id]
		if !matchesSettingsLabel(group.label, words) {
			pages = slices.DeleteFunc(pages, func(page settingsPage) bool { return !page.matches(words) })
			if len(pages) == 0 {
				return false
			}
		}
	}
	label := settingsLabel(c, group.label)
	tooltip := label
	if settingsTextWidth(c, label) <= settingsNavigationWidth(c)-72 {
		tooltip = ""
	}
	role := "down"
	if collapsed {
		role = "right"
	}
	setCollapsed := func(value bool) {
		states := &state.collapsed
		if searching {
			states = &state.searchCollapsed
		}
		if *states == nil {
			*states = make(map[string]bool)
		}
		(*states)[group.id] = value
	}
	ui.Column(c).FillWidth().Padding(3, 0).Children(func() {
		row := d.iconRow(c.Key("category"), label, role, state.page == group.id, true).
			FillWidth().MinWidth(0).Clip().Tooltip(tooltip).Radius(4).FontWeight(500).Role(ui.RoleDisclosure).Expanded(!collapsed)
		settingsNavigationKeys(rows, row)
		if row.Pressed() {
			row.Background(paletteColors(c).hover)
		}
		row.OnClick(func() {
			d.navigateSettingsPage(group.id, func() { setCollapsed(!collapsed) })
		})
		row.OnShortcut(0, ui.KeyLeft, func() { setCollapsed(true) })
		if collapsed {
			row.OnShortcut(0, ui.KeyRight, func() { setCollapsed(false) })
			return
		}
		children := ui.Column(c.Key("children")).Padding(0, 0, 0, 26).FillWidth()
		row.Controls(children)
		children.Children(func() {
			for i, page := range pages {
				child := d.settingsPageButton(c.Key(page.id), page).FillWidth().
					OnClick(func() { d.selectSettingsPage(page.id) }).OnShortcut(0, ui.KeyLeft, func() { row.Focus() })
				settingsNavigationKeys(rows, child)
				if i == 0 {
					row.OnShortcut(0, ui.KeyRight, func() { child.Focus() })
				}
			}
		})
	})
	return true
}

func settingsNavigationKeys(rows *[]ui.Element, row ui.Element) {
	index := len(*rows)
	*rows = append(*rows, row)
	for _, step := range []struct {
		key   ui.Key
		delta int
	}{{ui.KeyUp, -1}, {ui.KeyDown, 1}} {
		row.OnShortcut(0, step.key, func() {
			if next := index + step.delta; next >= 0 && next < len(*rows) {
				(*rows)[next].Focus()
				(*rows)[next].ScrollIntoView()
			}
		})
	}
}

func (d *Desktop) settingsContentSearch(c *ui.Context, width, height float32) {
	state := &d.pluginUI.settings
	previous := state.contentQuery
	label := settingsLabel(c, "settings.search")
	ui.SearchField(c.Key("content-search"), &state.contentQuery).Label(label).Placeholder(label).
		Width(width).MinWidth(0).Shrink(0).Clip().Height(height).OnChange(func() {
		next := state.contentQuery
		state.contentQuery = previous
		d.leavePaletteEditor(func() {
			state.contentQuery, state.returnQuery, state.focusedField = next, "", ""
			state.scroll.Y = 0
		})
	})
}

func (d *Desktop) settingsToolbar(c *ui.Context, headerHeight, controlHeight float32) {
	state := &d.pluginUI.settings
	page := state.page
	width := settingsContentWidth(c) + settingsContentGutter
	searchWidth := min(320, width*0.38)
	ui.Row(c).Height(headerHeight).Shrink(0).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
		title := d.currentSettingsPath(c.Locale(), page)
		searching := strings.TrimSpace(state.contentQuery) != ""
		if searching {
			title = settingsLabel(c, "settings.results")
		} else if d.palettes.editor != nil {
			title += " / " + appLabel(c, "theme.editor")
		}
		settingsLine(c.Key("settings-title"), title).Role(ui.RoleHeading).Level(1).
			FontSize(15 * settingsScale(c)).Grow(1).Basis(0)
		if state.returnQuery != "" && !searching {
			back := settingsLabel(c, "settings.back_to_results")
			d.settingsActionIcon(c.Key("settings-back-to-results"), "back", back).
				Size(controlHeight, controlHeight).Shrink(0).
				OnClick(func() { d.leavePaletteEditor(d.restoreSettingsResults) })
		}
		d.settingsContentSearch(c, searchWidth, controlHeight)
		label := settingsLabel(c, "settings.reset_all")
		resetWidth := min(settingsActionWidth(c, label)+4, width*0.40)
		settingsFlatButton(c.Key("reset-defaults"), label, nil).
			Width(resetWidth).Height(controlHeight).Shrink(0).
			Disabled(searching || d.settingsResetBusy() || len(d.settingsResetScope(page)) == 0).
			Tooltip(label).OnClick(func() {
			d.leavePaletteEditor(func() { state.resetPage, state.resetConfirm = page, true })
		})
	})
	settingsHeaderDivider(c)
}

func settingsHeaderDivider(c *ui.Context) {
	ui.Box(c.Key("header-divider")).FillWidth().Height(1).Shrink(0).Background(paletteColors(c).divider)
}

func settingChoice(c *ui.Context, current, prefix, key string, values []string, disabled bool, choose func(string)) {
	settingsChoiceButton(c, key, settingsLabel(c, prefix+current), disabled, func(menu *ui.Menu) {
		for _, id := range values {
			if menu.Item(settingsLabel(c, prefix+id)).Checked(id == current).Chosen() {
				choose(id)
			}
		}
	})
}

func settingsSwitch(c *ui.Context, value *bool) ui.Element {
	colors := paletteColors(c)
	track, knob := colors.track, colors.action
	if *value {
		track, knob = colors.action, colors.actionText
	}
	return ui.SwitchBase(c, value).Size(36, 20).Radius(10).Background(track).
		Draw(func(p *ui.Painter, rect ui.Rect) {
			x := rect.X + 2
			if *value {
				x += rect.W - rect.H
			}
			p.Fill(ui.Rect{X: x, Y: rect.Y + 2, W: 16, H: 16}, knob, 8)
		})
}

func settingsScale(c *ui.Context) float32 {
	return max(1, c.Theme().FontSize/13)
}

func settingsNavigationWidth(c *ui.Context) float32 {
	return float32(math.Round(224 * float64(settingsScale(c))))
}

func settingsChoiceWidth(c *ui.Context) float32 {
	return float32(math.Round(180 * float64(settingsScale(c))))
}

func settingsChoiceButton(c *ui.Context, key, value string, disabled bool, items func(*ui.Menu)) ui.Element {
	colors := paletteColors(c)
	width := settingsChoiceWidth(c)
	height := max(float32(30), c.Theme().FontSize+10)
	if key == "defaultFeature" {
		width = 180
	}
	button := ui.ButtonBase(c.Key(key)).Width(width).MinWidth(128).Shrink(1).Height(height).
		Padding(0, 11).Gap(8).Clip().AlignItems(ui.Center).Border(1, colors.border).Radius(4).
		Background(colors.surface).Disabled(disabled).Label(settingsLabel(c, "setting."+key)).Tooltip(value).PopoverMenuButton(items)
	if button.Hovered() && !disabled {
		button.Background(colors.hover)
	}
	button.Children(func() {
		ui.Text(c, value).MinWidth(0).Grow(1).SingleLine()
		ui.Icon(c, settingsChoiceIcon).Size(16, 16).TextColor(colors.muted).Shrink(0)
	})
	return button
}

func (d *Desktop) generalSettingsFields(c *ui.Context) []settingField {
	state := &d.pluginUI.settings
	saved := state.values
	value := saved
	disabled := state.busy || state.err != nil
	return []settingField{
		{"defaultFeature", func() {
			features := []string{"app"}
			for _, feature := range d.shellFeatures() {
				if preferences.WorkspaceFeatureForPage(feature.id) != "" {
					features = append(features, feature.id)
				}
			}
			settingChoice(c, value.StartupPage, "feature.", "defaultFeature", features, disabled, func(id string) {
				value.StartupPage = id
				d.updateSettings(saved, value)
			})
		}},
		{"windowCloseMode", func() {
			settingChoice(c, value.WindowClose, "close.", "windowCloseMode", []string{"quit", "minimize"}, disabled, func(id string) {
				value.WindowClose = id
				d.updateSettings(saved, value)
			})
		}},
		{"language", func() {
			settingChoice(c, value.Language, "language.", "language", []string{"en", "zh-Hans"}, state.busy || state.err != nil, func(id string) {
				value.Language = id
				d.updateSettings(saved, value)
			})
		}},
	}
}

func (d *Desktop) appearanceSettingsFields(c *ui.Context) []settingField {
	state := &d.pluginUI.settings
	saved := state.values
	value := saved
	disabled := state.busy || state.err != nil
	return []settingField{
		{"theme", func() {
			settingChoice(c, value.Theme, "theme.", "theme", []string{"light", "dark", "system"}, disabled, func(id string) {
				value.Theme = id
				d.updateSettings(saved, value)
			})
		}},
		{"fontSize", func() {
			settingsChoiceButton(c, "fontSize", strconv.Itoa(value.FontSize)+" px", disabled, func(menu *ui.Menu) {
				for _, size := range []int{12, 13, 14, 15, 16, 18, 20, 22} {
					if menu.Item(strconv.Itoa(size) + " px").Checked(size == value.FontSize).Chosen() {
						value.FontSize = size
						d.updateSettings(saved, value)
					}
				}
			})
		}},
		{"numberFormat", func() {
			settingChoice(c, string(value.NumberFormat), "option.number_", "numberFormat",
				[]string{string(preferences.CompactNumbers), string(preferences.GroupedNumbers)}, disabled, func(id string) {
					value.NumberFormat = preferences.NumberFormat(id)
					d.updateSettings(saved, value)
				})
		}},
	}
}

func (d *Desktop) appearanceSettingsPreview(c *ui.Context) {
	d.paletteSettings(c)
	settingsSectionHeading(c.Key("text-preview-heading"), settingsLabel(c, "settings.font_preview"))
	ui.Column(c).FillWidth().Padding(12, 4).Gap(8).Children(func() {
		ui.Text(c, settingsLabel(c, "settings.font_sample")).Wrap()
		settingsButton(c.Key("sample-button"), settingsLabel(c, "settings.button_preview"))
	})
}

func (d *Desktop) fileBrowsingSettingsFields(c *ui.Context) []settingField {
	state := &d.pluginUI.settings
	saved := state.values
	value := saved
	disabled := state.busy || state.err != nil
	return []settingField{
		{"layout", func() {
			settingChoice(c, value.FileLayout, "layout.", "layout", []string{"Details", "Grid", "Tree", fileColumnsMode}, disabled, func(id string) {
				value.FileLayout = id
				d.updateSettings(saved, value)
			})
		}},
		{"openWith", func() {
			settingChoice(c, string(value.FileOpen), "openWith.", "openWith",
				[]string{string(preferences.OpenInSystemApplication), string(preferences.OpenInFileInformation)},
				disabled, func(id string) {
					value.FileOpen = preferences.FileOpenMode(id)
					d.updateSettings(saved, value)
				})
		}},
		{"completion", func() {
			settingsSwitch(c.Key("completion"), &value.PathCompletion).Disabled(disabled).
				Label(settingsLabel(c, "setting.completion")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"fileInfoOnHover", func() {
			settingsSwitch(c.Key("file-info-on-hover"), &value.FileInfoOnHover).Disabled(disabled).
				Label(settingsLabel(c, "setting.fileInfoOnHover")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"foldersFirst", func() {
			spec := d.settings.Sort
			settingsSwitch(c.Key("folders-first"), &spec.FoldersFirst).Label(settingsLabel(c, "setting.foldersFirst")).
				OnChange(func() { d.setSort(spec) })
		}},
		{"hidden", func() {
			settingsSwitch(c.Key("show-hidden-files"), &value.ShowHidden).Disabled(disabled).
				Label(settingsLabel(c, "setting.hidden")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"row_size", func() { d.appearanceFileSize(c, false) }},
		{"tile_size", func() { d.appearanceFileSize(c, true) }},
		{"fileTableAlignment", func() {
			settingChoice(c, string(value.FileTableAlignment), "tableAlignment.", "fileTableAlignment",
				[]string{string(preferences.FileTableStart), string(preferences.FileTableCenter), string(preferences.FileTableEnd)},
				disabled, func(id string) {
					value.FileTableAlignment = preferences.FileTableAlignment(id)
					d.updateSettings(saved, value)
				})
		}},
	}
}

func (d *Desktop) fileOperationSettingsFields(c *ui.Context) []settingField {
	state := &d.pluginUI.settings
	saved := state.values
	value := saved
	disabled := state.busy || state.err != nil
	internalDrop := value.InternalDrop
	if internalDrop == "" {
		internalDrop = preferences.MoveOnInternalDrop
	}
	current := value.NameConflict
	if current == "" {
		current = preferences.AskConflicts
	}
	return []settingField{
		{"confirm", func() {
			settingsSwitch(c.Key("confirm-trash"), &value.ConfirmTrash).Disabled(disabled).
				Label(settingsLabel(c, "setting.confirm")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"conflict", func() {
			settingChoice(c, string(current), "option.", "conflict",
				[]string{string(preferences.AskConflicts), string(preferences.KeepBothConflicts), string(preferences.SkipConflicts)},
				d.pluginUI.settings.busy, func(id string) {
					value.NameConflict = preferences.ConflictPolicy(id)
					d.updateSettings(saved, value)
				})
		}},
		{"internalDrop", func() {
			settingChoice(c, string(internalDrop), "drag.", "internalDrop",
				[]string{string(preferences.MoveOnInternalDrop), string(preferences.CopyOnInternalDrop)},
				d.pluginUI.settings.busy, func(id string) {
					value.InternalDrop = preferences.InternalDropAction(id)
					d.updateSettings(saved, value)
				})
		}},
	}
}

func (d *Desktop) resourceTaskSettings(c *ui.Context) {
	ui.Row(c).MinHeight(52).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Spacer(c)
		settingsButton(c, settingsLabel(c, "settings.open_tasks")).OnClick(func() { d.tasks.show = true })
	})
}
