package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

type settingField struct {
	key     string
	control func()
}

func (d *Desktop) settingsRows(c *ui.Context, fields ...settingField) {
	for _, field := range fields {
		label := "setting." + field.key
		d.settingsPropertyRow(c.Key(field.key), "", field.key, settingsLabel(c, label), settingsLabel(c, label+".hint"), field.control)
	}
}

func settingsPageLabelKey(page string) string {
	if page == "automation" {
		return page
	}
	return "settings." + page
}

func settingsPath(locale, page string) string {
	title := settingsLabelFor(locale, settingsPageLabelKey(page))
	for _, group := range settingsGroups {
		category := settingsLabelFor(locale, group.label)
		if group.id == page {
			return category
		}
		if slices.Contains(group.pages, page) {
			return category + " / " + title
		}
	}
	return title
}

func (d *Desktop) currentSettingsPath(locale, page string) string {
	if provider, contribution, found := d.registeredSettingsPage(page); found {
		return settingsLabelFor(locale, "settings.plugins") + " / " +
			provider.Localized(locale, "title."+contribution.ID, contribution.Label)
	}
	return settingsPath(locale, page)
}

func (d *Desktop) locateSetting(page, field string) {
	d.navigateSettingsPage(page, func() {
		state := &d.pluginUI.settings
		state.focusedField, state.locatePending = field, true
		if page == "remote_client" && strings.HasPrefix(field, "remote.") {
			d.remote.editOpen, d.remote.editField = true, field
		}
		for _, group := range settingsGroups {
			if slices.Contains(group.pages, page) {
				delete(state.collapsed, group.id)
				delete(state.searchCollapsed, group.id)
				break
			}
		}
	})
}

func (d *Desktop) restoreSettingsResults() {
	state := &d.pluginUI.settings
	if state.returnQuery != "" {
		state.contentQuery, state.returnQuery, state.focusedField = state.returnQuery, "", ""
		state.scroll.Y = 0
	}
}

type settingsSearchEntry struct {
	field, labelKey string
}

var settingsSearchEntries = map[string][]settingsSearchEntry{
	"general":    {{"software_updates", "updates.section"}},
	"appearance": {{"palettes", "theme.title"}},
	"icons":      {{"custom_icons", "settings.icons"}, {"replace_icon", "icons.replace"}},
	"ignored": {
		{"ignored.rules", "ignore.patterns"},
		{"ignored.rules", "ignore.use_gitignore"},
	},
	"workspaces": {{"workspace.add", "workspace.add"}, {"workspace.mount", "workspace.mount"}},
	"cache": {
		{"cacheLimit", "setting.cacheLimit"},
		{"auto_cleanup", "setting.auto_cleanup"},
		{"cache_cleanup_interval", "setting.cache_cleanup_interval"},
		{"generated_retention_days", "setting.generated_retention_days"},
		{"downloaded_retention_days", "setting.downloaded_retention_days"},
		{"cache.actions", "cache.clean_unused"},
		{"cache.actions", "cache.rebuild"},
	},
	"tasks": {{"open_tasks", "settings.open_tasks"}},
	"remote_host": {
		{"remote.status", "settings.section.server_status"},
		{"remote.transfer_policy", "remote.transfer_policy"},
		{"compression_min", "remote.policy.compression_min"},
		{"small_file_max", "remote.policy.small_file_max"},
		{"batch_min", "remote.policy.batch_min"},
		{"batch_max", "remote.policy.batch_max"},
		{"savings", "remote.policy.savings"},
		{"file_max", "remote.policy.file_max"},
		{"archive_max", "remote.policy.archive_max"},
		{"comparison_max", "remote.policy.comparison_max"},
		{"checkpoint", "remote.policy.checkpoint"},
	},
	"remote_client": {
		{"remote.name", "remote.name"},
		{"remote.endpoint", "remote.endpoint"},
		{"remote.key", "remote.key"},
	},
	"automation": {
		{"local_mcp", "settings.local_mcp"},
		{"allow_file_changes", "automation.allow_file_changes"},
		{"allow_mount_changes", "automation.allow_mount_changes"},
		{"allow_administration", "automation.allow_administration"},
	},
	"plugin_overview": {
		{"install_plugin", "settings.install"},
		{"toggle_plugin", "plugins.enable"},
		{"toggle_plugin", "plugins.disable"},
		{"remove_plugin", "settings.uninstall_plugin"},
		{"restore_plugin", "settings.restore_builtin"},
	},
}

var pluginSearchEntries = map[string][]settingsSearchEntry{
	"image-thumbnails": {
		{"enabled_formats", "gasset.thumbnail.common.settings.formats"},
		{"size_mode", "gasset.thumbnail.common.settings.size"},
		{"max_source_mib", "gasset.thumbnail.common.settings.source_limit"},
		{"max_decode_megapixels", "gasset.thumbnail.common.settings.pixel_limit"},
	},
	"unity": {
		{"auto_detect_projects", "gasset.types.unity.settings.detect"},
		{"auto_apply_ignores", "gasset.types.unity.settings.auto_ignore"},
		{"default_ignore_patterns", "gasset.types.unity.settings.patterns"},
	},
}

func (d *Desktop) searchEntries(page settingsPage) []settingsSearchEntry {
	if (d.localProviderSettingsPage(page.id) || page.id == "automation") && d.remote.active != "" {
		return nil
	}
	switch page.id {
	case "shortcuts":
		var entries []settingsSearchEntry
		for _, group := range shortcuts.Groups {
			for _, command := range group.Commands {
				entries = append(entries, settingsSearchEntry{command.ID, "gasset.app.shortcut." + command.ID})
			}
		}
		return entries
	case "history":
		var entries []settingsSearchEntry
		for _, provider := range settingsHistoryProviders {
			if d.settingsProviderInstalled(provider) {
				entries = append(entries, settingsSearchEntry{provider + ".visible_count", "settings.history." + provider})
			}
		}
		return entries
	case "thumbnails", "unity":
		provider := settingsPageProvider(page.id)
		if d.settingsProviderInstalled(provider) {
			return pluginSearchEntries[provider]
		}
		return nil
	}
	entries := settingsSearchEntries[page.id]
	if page.id == "general" && d.updates.status.Phase == "" {
		return nil
	}
	if page.id == "plugin_overview" && d.remote.active != "" {
		entries = slices.DeleteFunc(slices.Clone(entries), func(entry settingsSearchEntry) bool { return entry.field == "install_plugin" })
	}
	return entries
}

func (d *Desktop) settingsResults(c *ui.Context) {
	words := settingsSearchWords(d.pluginUI.settings.contentQuery)
	ui.Column(c.Key("results")).FillWidth().MinWidth(0).Children(func() {
		results := 0
		for _, group := range settingsGroups {
			for _, page := range d.settingsPages(group) {
				fields := slices.DeleteFunc(d.editableSettingsFields(c, page.id), func(field settingField) bool {
					return !(settingsSearchEntry{field.key, "setting." + field.key}).matches(words)
				})
				var entries []settingsSearchEntry
				for _, entry := range d.searchEntries(page) {
					if entry.matches(words) {
						entries = append(entries, entry)
					}
				}
				if len(fields)+len(entries) == 0 {
					continue
				}
				results += len(fields) + len(entries)
				d.settingsPageResults(c, page.id, fields, entries)
			}
		}
		if results == 0 {
			ui.Text(c, settingsLabel(c, "settings.no_results")).Padding(12, 4).Wrap().TextColor(c.Theme().TextMuted)
		}
	})
}

func (d *Desktop) settingsPageResults(c *ui.Context, page string, fields []settingField, entries []settingsSearchEntry) {
	width := settingsContentWidth(c) - 2*settingsFormInset
	locateLabel := settingsLabel(c, "settings.locate")
	locateWidth := settingsActionWidth(c, locateLabel) + 8
	fieldWidth := min(settingsPropertyWidth(c), max(0, width-locateWidth-settingsRowGap))
	controlWidth := locateWidth + settingsRowGap + fieldWidth
	showControls := func(field, title string, control func()) {
		settingsButton(c.Key("settings-locate"), locateLabel).Width(locateWidth).Shrink(0).
			Tooltip(title).OnClick(func() { d.locateSetting(page, field) })
		if control != nil {
			ui.Row(c.Key("match-control")).Width(fieldWidth).MinWidth(0).Shrink(0).Gap(settingsRowGap).
				AlignItems(ui.Center).Justify(ui.End).Children(control)
		} else {
			ui.Box(c).Width(fieldWidth).Shrink(0).PassThrough()
		}
	}
	ui.Column(c.Key(page)).FillWidth().MinWidth(0).ClipX().Children(func() {
		ui.Text(c.Key("heading"), d.currentSettingsPath(c.Locale(), page)).MinWidth(0).Role(ui.RoleHeading).Level(2).
			FontSize(15*settingsScale(c)).Bold().Padding(10, 4).Wrap()
		settingsRowDivider(c.Key("heading-rule"))
		for _, field := range fields {
			label := "setting." + field.key
			title := settingsLabel(c, label)
			fieldContext := c.Key(field.key)
			settingsFieldRow(fieldContext, title, settingsLabel(c, label+".hint"), controlWidth, false, func() {
				showControls(field.key, title, func() {
					d.settingsResetButton(fieldContext, title, "", field.key)
					field.control()
				})
			})
		}
		for _, entry := range entries {
			title := entry.label(c.Locale(), "")
			row := ui.Row(c.Key(entry.labelKey)).MinHeight(50).Padding(0, settingsFormInset)
			settingsFormRow(c, row, width, controlWidth, func() {
				ui.Text(c, title).Wrap()
			}, func() {
				showControls(entry.field, title, nil)
			})
			settingsRowDivider(c.Key(entry.labelKey + "-rule"))
		}
	})
}

func (entry settingsSearchEntry) label(locale, suffix string) string {
	key := entry.labelKey + suffix
	if strings.HasPrefix(key, "gasset.") {
		label := surfaceLabel(locale, key)
		if label != key {
			return label
		}
		return ""
	}
	return settingsLabelFor(locale, key)
}

func (entry settingsSearchEntry) matches(words []string) bool {
	for _, locale := range []string{"en", "zh-Hans"} {
		if matchesSettingsWords(entry.field+" "+entry.label(locale, "")+" "+entry.label(locale, ".hint")+" "+settingsLabelFor(locale, "settings.hint."+entry.field)+" "+settingsLabelFor(locale, "settings.hint.server."+entry.field), words) {
			return true
		}
	}
	return false
}

func settingsSearchWords(query string) []string {
	return strings.Fields(strings.ToLower(query))
}

func matchesSettingsLabel(key string, words []string) bool {
	return matchesSettingsWords(settingsLabelFor("en", key), words) ||
		matchesSettingsWords(settingsLabelFor("zh-Hans", key), words)
}

func matchesSettingsWords(text string, words []string) bool {
	text = strings.ToLower(text)
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return len(words) != 0
}
