package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type settingsPage struct {
	id          string
	en, chinese string
}

func (p settingsPage) title(locale string) string {
	if p.en != "" {
		if locale == "zh-Hans" && p.chinese != "" {
			return p.chinese
		}
		return p.en
	}
	return settingsLabelFor(locale, settingsPageLabelKey(p.id))
}

func (p settingsPage) matches(words []string) bool {
	return matchesSettingsWords(p.title("en"), words) || matchesSettingsWords(p.title("zh-Hans"), words)
}

func (d *Desktop) settingsPages(group settingsGroup) []settingsPage {
	pages := make([]settingsPage, 0, len(group.pages))
	for _, id := range group.pages {
		pages = append(pages, settingsPage{id: id})
	}
	if group.id == "plugins" && d.remote.active == "" {
		for _, provider := range d.pluginUI.packages {
			if provider.Active() {
				for _, page := range provider.Settings {
					key := "title." + page.ID
					pages = append(pages, settingsPage{id: pluginPageID(provider, page),
						en: provider.Localized("en", key, page.Label), chinese: provider.Localized("zh-Hans", key, page.Label)})
				}
			}
		}
	}
	return pages
}

func pluginPageID(provider plugins.Package, page sdk.SettingsPage) string {
	if provider.Builtin {
		return page.ID
	}
	return "plugin." + provider.ID + "." + page.ID
}

func (d *Desktop) registeredSettingsPage(id string) (plugins.Package, sdk.SettingsPage, bool) {
	for _, provider := range d.pluginUI.packages {
		if provider.Active() {
			for _, page := range provider.Settings {
				if pluginPageID(provider, page) == id {
					return provider, page, true
				}
			}
		}
	}
	return plugins.Package{}, sdk.SettingsPage{}, false
}

func (d *Desktop) settingsPageButton(c *ui.Context, page settingsPage) ui.Element {
	return d.settingsNavigationRow(c, page.title(c.Locale()), page.id, d.pluginUI.settings.page == page.id)
}

type settingsSection struct {
	label  string
	fields []string
}

var settingsSections = map[string][]settingsSection{
	"general": {
		{"startup", []string{"defaultFeature", "windowCloseMode"}},
		{"language", []string{"language"}},
	},
	"appearance": {{"theme_text", []string{"theme", "fontSize", "numberFormat"}}},
	"files": {
		{"browsing", []string{"layout", "openWith", "completion", "fileInfoOnHover"}},
		{"list_thumbnails", []string{"foldersFirst", "hidden", "row_size", "tile_size", "fileTableAlignment"}},
	},
	"file_actions": {
		{"delete_conflicts", []string{"confirm", "conflict"}},
		{"drag_drop", []string{"internalDrop"}},
	},
	"terminal": {
		{"session_start", []string{"terminal.position", "terminal.shell", "terminal.directory"}},
		{"terminal_appearance", []string{"terminal.theme", "terminal.font", "terminal.fontSize", "terminal.lineHeight", "terminal.cellWidth"}},
		{"terminal_interaction", []string{"terminal.scrollSpeed", "terminal.copySelect", "terminal.cursor", "terminal.blink", "terminal.scrollback"}},
	},
}

var settingsHistoryProviders = []string{"artboards", "class-diagrams", "mind-maps"}

func settingsSectionHeading(c *ui.Context, label string) {
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		ui.Text(c.Key("title"), label).Role(ui.RoleHeading).Level(2).MinWidth(0).FillWidth().Wrap().
			FontSize(13*settingsScale(c)).Bold().Padding(14, settingsFormInset, 7)
		settingsRowDivider(c.Key("heading-rule"))
	})
}

func (d *Desktop) renderSettingsSelection(c *ui.Context, id string) {
	for _, group := range settingsGroups {
		if group.id == id {
			for _, page := range d.settingsPages(group) {
				d.renderSettingsSection(c, page.id, page.title(c.Locale()))
			}
			return
		}
	}
	if id == "" {
		id = "general"
	}
	d.renderSettingsSection(c, id, "")
}

func (d *Desktop) renderSettingsSection(c *ui.Context, id, heading string) {
	ui.Column(c.Key(id)).FillWidth().MinWidth(0).ClipX().Children(func() {
		if heading != "" {
			settingsSectionHeading(c.Key("page-heading"), heading)
		}
		d.settingsPageIntroduction(c.Key("page-introduction"), id)
		ui.Column(c.Key("page-controls")).FillWidth().MinWidth(0).Children(func() { d.renderSettingsPage(c, id) })
	})
}

func (d *Desktop) settingsPageIntroduction(c *ui.Context, id string) {
	if _, page, ok := d.registeredSettingsPage(id); ok && page.Kind == "thumbnail-formats" {
		return
	}
	ui.Column(c).FillWidth().MinWidth(0).Gap(5).Padding(12, settingsFormInset, 4).Children(func() {
		scope := "application"
		switch id {
		case "workspaces":
			scope = "registrations"
		case "ignored":
			scope = "rules"
		case "unity":
			scope = "unity"
		case "cache":
			scope = "cache"
		case "remote_client":
			scope = "connections"
		case "history", "thumbnails":
			scope = "local_provider"
		case "automation":
			scope = "authorization"
		case "remote_host":
			scope = "server"
		case "plugin_overview":
			scope = "host"
		case "tasks":
			scope = "tasks"
		}
		ui.Text(c.Key("scope"), settingsLabel(c, "settings.scope."+scope)).MinWidth(0).Wrap().
			FontSize(11 * settingsScale(c)).TextColor(paletteColors(c).muted)
		summary := "settings.summary." + id
		if id == "plugin_overview" && d.remote.active != "" {
			summary = "settings.summary.remote_plugins"
		}
		ui.Text(c.Key("summary"), settingsLabel(c, summary)).MinWidth(0).Wrap().
			FontSize(12 * settingsScale(c)).TextColor(paletteColors(c).muted)
	})
}

func (d *Desktop) renderSettingsPage(c *ui.Context, id string) {
	if d.localProviderSettingsPage(id) && d.remote.active != "" {
		d.settingsUnavailable(c, "settings.local_provider_only")
		return
	}
	if provider, page, ok := d.registeredSettingsPage(id); ok {
		switch page.Kind {
		case "unity":
			d.unityPluginSettings(c)
		case "thumbnail-formats":
			settingsSectionHeading(c.Key("formats-heading"), settingsLabel(c, "settings.section.thumbnail_formats"))
			for _, kind := range provider.Types {
				settingsLine(c.Key(kind.ID), provider.Localized(c.Locale(), "type."+kind.ID, kind.Label)).Padding(10, settingsFormInset)
				settingsRowDivider(c.Key(kind.ID + "-rule"))
			}
			if page.Note != "" {
				ui.Text(c.Key("note"), provider.Localized(c.Locale(), "note."+page.ID, page.Note)).Wrap().
					Padding(12, settingsFormInset).TextColor(paletteColors(c).muted)
			}
		}
		return
	}
	fields := d.editableSettingsFields(c, id)
	for _, section := range settingsSections[id] {
		ui.Column(c.Key(section.label)).FillWidth().MinWidth(0).Children(func() {
			settingsSectionHeading(c, settingsLabel(c, "settings.section."+section.label))
			var rows []settingField
			for _, key := range section.fields {
				for _, field := range fields {
					if field.key == key {
						rows = append(rows, field)
					}
				}
			}
			d.settingsRows(c, rows...)
		})
	}
	switch id {
	case "general":
		ui.Text(c, settingsLabel(c, "settings.language_fallback")).MinWidth(0).Wrap().
			Padding(8, settingsFormInset).FontSize(12 * settingsScale(c)).TextColor(paletteColors(c).muted)
		d.softwareUpdateSettings(c.Key("software-updates"))
	case "appearance":
		d.appearanceSettingsPreview(c)
	case "icons":
		d.iconSettings(c)
	case "shortcuts":
		d.shortcutSettings(c)
	case "ignored":
		d.ignoreSettings(c)
	case "workspaces":
		settingsSectionHeading(c.Key("workspaces-heading"), settingsLabel(c, "settings.section.workspaces"))
		d.workspaceSettings(c)
	case "cache":
		d.cacheSettings(c)
	case "tasks":
		settingsSectionHeading(c.Key("tasks-heading"), settingsLabel(c, "settings.section.tasks"))
		d.resourceTaskSettings(c)
	case "automation":
		d.automationView(c)
	case "remote_client":
		settingsSectionHeading(c.Key("connections-heading"), settingsLabel(c, "settings.section.connections"))
		d.remoteSettings(c)
	case "remote_host":
		d.remoteHostSettings(c)
	case "plugin_overview":
		settingsSectionHeading(c.Key("packages-heading"), settingsLabel(c, "settings.section.packages"))
		d.pluginList(c)
	case "history":
		d.consolidatedHistorySettings(c)
	case "thumbnails":
		provider := settingsPageProvider(id)
		if !d.settingsProviderInstalled(provider) {
			d.settingsUnavailable(c, "settings.provider_unavailable")
			return
		}
		d.commonThumbnailSettings(c)
	case "unity", "production-media":
		d.settingsUnavailable(c, "settings.provider_unavailable")
	default:
		if strings.HasPrefix(id, "plugin.") {
			d.settingsUnavailable(c, "settings.provider_unavailable")
		}
	}
}

func (d *Desktop) editableSettingsFields(c *ui.Context, id string) []settingField {
	switch id {
	case "general":
		return d.generalSettingsFields(c)
	case "appearance":
		return d.appearanceSettingsFields(c)
	case "files":
		return d.fileBrowsingSettingsFields(c)
	case "file_actions":
		return d.fileOperationSettingsFields(c)
	case "terminal":
		return d.terminalSettingsFields(c)
	}
	return nil
}

func (d *Desktop) localProviderSettingsPage(id string) bool {
	return id == "history" || id == "thumbnails" || id == "unity" || id == "production-media" || strings.HasPrefix(id, "plugin.")
}

func settingsPageProvider(id string) string {
	if id == "thumbnails" {
		return "image-thumbnails"
	}
	return id
}

func (d *Desktop) settingsProviderInstalled(id string) bool {
	return slices.ContainsFunc(d.pluginUI.packages, func(provider plugins.Package) bool { return provider.Builtin && provider.ID == id })
}

func (d *Desktop) settingsUnavailable(c *ui.Context, key string) {
	ui.Text(c, settingsLabel(c, key)).MinWidth(0).Wrap().Padding(16, settingsFormInset).TextColor(paletteColors(c).muted)
}

func (d *Desktop) consolidatedHistorySettings(c *ui.Context) {
	settingsSectionHeading(c.Key("history-heading"), settingsLabel(c, "settings.section.history"))
	if d.runtime == nil || d.runtime.History == nil {
		d.settingsUnavailable(c, "settings.provider_unavailable")
		return
	}
	shown := false
	for _, provider := range settingsHistoryProviders {
		if d.settingsProviderInstalled(provider) {
			ui.Column(c.Key(provider)).FillWidth().MinWidth(0).Children(func() {
				d.documentHistorySettings(c, provider)
			})
			shown = true
		}
	}
	if !shown {
		d.settingsUnavailable(c, "settings.provider_unavailable")
	}
}
