package desktop

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

var cacheSettingsIcon = outlineIcon(`<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.66 3.58 3 8 3s8-1.34 8-3V5M4 12c0 1.66 3.58 3 8 3s8-1.34 8-3"/>`)

type cacheSettingsState struct {
	workspace, kind    string
	session            *library.Session
	status             thumbnails.Stats
	ready, dirty, busy bool
	err                error
	note               string
}

func (d *Desktop) cacheSettings(c *ui.Context) {
	if d.runtime == nil || d.runtime.Thumbnails == nil {
		d.settingsUnavailable(c, "settings.provider_unavailable")
		return
	}
	state := &d.cache
	cache := d.runtime.Thumbnails
	owners := make([]library.Workspace, 0, len(d.settings.Workspaces))
	for _, workspace := range d.settings.Workspaces {
		if d.readyWorkspaceSession(workspace.ID) != nil {
			owners = append(owners, workspace)
		}
	}
	session := d.readyWorkspaceSession(state.workspace)
	if session == nil {
		session = d.readyWorkspaceSession(d.settings.Active)
		if session == nil && len(owners) > 0 {
			session = d.readyWorkspaceSession(owners[0].ID)
		}
	}
	if !state.busy && (state.session != session || state.dirty) {
		d.loadCacheUsage(session)
	}
	if state.err != nil {
		ui.Text(c, state.err.Error()).Wrap().TextColor(c.Theme().Danger)
	}
	if err := cache.PolicyError(); err != nil {
		ui.Text(c, err.Error()).Wrap().TextColor(c.Theme().Danger)
	}
	settingsSectionHeading(c.Key("usage-heading"), settingsLabel(c, "settings.section.cache_usage"))
	if len(owners) == 0 {
		ui.Text(c, appLabel(c, "cache.no_workspace")).Wrap().TextColor(c.Theme().TextMuted)
	} else {
		d.cacheWorkspaceRows(c, owners)
	}
	if state.note != "" {
		ui.Text(c, state.note).Wrap().TextColor(c.Theme().TextMuted)
	}
	settingsSectionHeading(c.Key("policy-heading"), settingsLabel(c, "settings.section.cache_policy"))
	d.cachePolicyRows(c, cache.Policy())
	if d.pluginUI.settings.page == "cache" {
		ui.Row(c).FillWidth().Children(func() {
			settingsFlatButton(c.Key("cache-tasks"), settingsLabel(c, "settings.tasks"), nil).
				OnClick(func() { d.selectSettingsPage("tasks") })
		})
	}
}

func (d *Desktop) cacheWorkspaceRows(c *ui.Context, owners []library.Workspace) {
	state := &d.cache
	title := ""
	for _, workspace := range owners {
		if workspace.ID == state.workspace {
			title = workspace.Name
			break
		}
	}
	ui.Row(c).FillWidth().MinHeight(36).Gap(settingsRowGap).AlignItems(ui.Center).Children(func() {
		label := appLabel(c, "settings.workspaces")
		settingsLine(c, label).Grow(1)
		settingsChoiceButton(c, "cache-workspace", title, state.busy, func(menu *ui.Menu) {
			for _, workspace := range owners {
				if menu.Item(workspace.Name).ID(workspace.ID).Checked(workspace.ID == state.workspace).Chosen() {
					state.workspace = workspace.ID
					state.note = ""
					d.loadCacheUsage(d.readyWorkspaceSession(workspace.ID))
				}
			}
		})
	})
	if !state.ready {
		ui.Text(c, appLabel(c, "ignore.loading")).TextColor(c.Theme().TextMuted)
		return
	}
	ui.Row(c).FillWidth().MinHeight(36).Gap(settingsRowGap).AlignItems(ui.Center).Children(func() {
		settingsLine(c, appLabel(c, "setting.generated_preview_usage")).Grow(1)
		settingsLine(c.Key("cache-usage"), byteSize(state.status.GeneratedBytes))
	})
	ui.Row(c).FillWidth().MinHeight(36).Gap(settingsRowGap).AlignItems(ui.Center).Children(func() {
		settingsLine(c, appLabel(c, "setting.downloaded_preview_usage")).Grow(1)
		settingsLine(c.Key("downloaded-preview-usage"), byteSize(state.status.DownloadedBytes))
	})
	row := ui.Row(c.Key("cache.actions")).FillWidth().MinHeight(36).Wrap().Gap(8).AlignItems(ui.Center)
	if d.pluginUI.settings.focusedField == "cache.actions" {
		row.Background(paletteColors(c).selected)
	}
	row.Children(func() {
		name := appLabel(c, "cache.all_types")
		if state.kind != "" {
			name = state.kind
		}
		settingsChoiceButton(c, "cache-type", name, state.busy, func(menu *ui.Menu) {
			if menu.Item(appLabel(c, "cache.all_types")).Checked(state.kind == "").Chosen() {
				state.kind = ""
			}
			for _, kind := range state.status.Types {
				if menu.Item(kind.Type).Checked(kind.Type == state.kind).Chosen() {
					state.kind = kind.Type
				}
			}
		})
		ui.Spacer(c)
		settingsFlatButton(c.Key("cache-rebuild"), appLabel(c, "cache.rebuild"), nil).Disabled(state.busy || len(state.status.Types) == 0).
			OnClick(func() { d.changeCacheContents(c.Locale(), true) })
		settingsFlatButton(c.Key("cache-clean"), appLabel(c, "cache.clean_unused"), nil).Disabled(state.busy).
			OnClick(func() { d.changeCacheContents(c.Locale(), false) })
	})
	ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
}

func (d *Desktop) cachePolicyRows(c *ui.Context, policy thumbnails.Policy) {
	state := &d.cache
	disabled := state.busy || d.closing
	rows := []settingField{
		{"cacheLimit", func() {
			const gib = 1 << 30
			quota := float64(policy.QuotaBytes) / gib
			ui.NumberInput(c.Key("cache-quota"), &quota, float64(thumbnails.MinQuotaBytes)/gib, float64(thumbnails.MaxQuotaBytes)/gib, 0.001).
				Width(180).Label(appLabel(c, "setting.cacheLimit")).Disabled(disabled).OnChange(func() {
				bytes := int64(math.Round(quota * gib))
				d.configureCache(func(next thumbnails.Policy) thumbnails.Policy {
					next.QuotaBytes = bytes
					return next
				})
			})
		}},
		{"auto_cleanup", func() {
			cleanup := policy.AutoCleanup
			settingsSwitch(c.Key("cache-auto-cleanup"), &cleanup).Disabled(disabled).
				Label(appLabel(c, "setting.auto_cleanup")).OnChange(func() {
				enabled := cleanup
				d.configureCache(func(next thumbnails.Policy) thumbnails.Policy {
					next.AutoCleanup = enabled
					return next
				})
			})
		}},
	}
	rows = append(rows, settingField{"cache_cleanup_interval", func() {
		seconds := float64(policy.IntervalSeconds)
		ui.NumberInput(c.Key("cache-cleanup-interval"), &seconds, thumbnails.MinCleanupSeconds, thumbnails.MaxCleanupSeconds, 30).
			Width(180).Label(appLabel(c, "setting.cache_cleanup_interval")).Disabled(disabled || !policy.AutoCleanup).OnChange(func() {
			interval := int(math.Round(seconds))
			d.configureCache(func(next thumbnails.Policy) thumbnails.Policy {
				next.IntervalSeconds = interval
				return next
			})
		})
	}})
	for _, field := range []struct {
		key  string
		days int
		set  func(*thumbnails.Policy, int)
	}{
		{"generated_retention_days", policy.GeneratedRetentionDays, func(next *thumbnails.Policy, days int) { next.GeneratedRetentionDays = days }},
		{"downloaded_retention_days", policy.DownloadedRetentionDays, func(next *thumbnails.Policy, days int) { next.DownloadedRetentionDays = days }},
	} {
		rows = append(rows, settingField{field.key, func() {
			days := float64(field.days)
			ui.NumberInput(c.Key(field.key), &days, 1, thumbnails.MaxRetentionDays, 1).
				Width(180).Label(appLabel(c, "setting."+field.key)).Disabled(disabled).OnChange(func() {
				d.configureCache(func(next thumbnails.Policy) thumbnails.Policy {
					field.set(&next, int(math.Round(days)))
					return next
				})
			})
		}})
	}
	d.settingsRows(c, rows...)
}

func (d *Desktop) loadCacheUsage(session *library.Session) {
	state := &d.cache
	state.busy, state.dirty, state.ready = session != nil, false, false
	state.err = nil
	if state.session != session {
		state.note, state.kind = "", ""
	}
	state.session = session
	if session == nil {
		state.workspace = ""
		return
	}
	state.workspace = session.Workspace.ID
	go func() {
		status, err := d.runtime.Thumbnails.Stats(d.context, session)
		d.window.Update(func() {
			state.busy = false
			if !d.closing {
				state.status, state.err, state.ready = status, err, err == nil
			}
		})
	}()
}

func (d *Desktop) changeCacheContents(locale string, rebuild bool) {
	state := &d.cache
	session := state.session
	if state.busy || d.closing || session == nil || session != d.readyWorkspaceSession(state.workspace) {
		return
	}
	state.busy, state.err, state.note = true, nil, ""
	kind := state.kind
	cache := d.runtime.Thumbnails
	go func() {
		var note string
		var err error
		label := func(key string) string { return surfaceLabel(locale, "gasset.app.cache."+key) }
		if rebuild {
			var kinds []string
			if kind != "" {
				kinds = []string{kind}
			}
			_, err = cache.Rebuild(d.context, session, kinds)
			note = label("rebuild_on_demand")
		} else {
			var cleaned thumbnails.Cleanup
			cleaned, err = cache.Clean(d.context, session, false)
			note = label("cleaned") + " · " + byteSize(cleaned.RemovedBytes) + " · " +
				strings.ReplaceAll(label("retained_leases"), "{count}", strconv.Itoa(cleaned.SkippedLeases))
		}
		status := thumbnails.Stats{}
		if err == nil {
			status, err = cache.Stats(d.context, session)
		}
		d.window.Update(func() {
			state.busy = false
			if !d.closing {
				state.err = err
				if err == nil {
					state.status, state.note = status, note
				}
			}
		})
	}()
}

func (d *Desktop) configureCache(edit func(thumbnails.Policy) thumbnails.Policy) {
	state := &d.cache
	if d.closing || state.busy || d.runtime == nil {
		return
	}
	cache := d.runtime.Thumbnails
	if current := cache.Policy(); edit(current) == current && cache.PolicyError() == nil {
		return
	}
	state.err, state.busy = nil, true
	go func() {
		err := cache.UpdatePolicy(d.context, edit)
		d.window.Update(func() {
			state.busy = false
			if !d.closing {
				state.err = err
			}
		})
	}()
}
