package desktop

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

type remoteHostState struct {
	view        string
	client      *remote.Client
	status      remote.HostStatus
	checked     time.Time
	busy        bool
	err         error
	draft       library.TransferPolicy
	reading     bool
	nextRead    time.Time
	change      uint64
	detailsOpen bool
}

const remoteHostRefreshInterval = 4 * time.Second

func (d *Desktop) remoteHostSettings(c *ui.Context) {
	state := &d.remote
	view, selected := state.views[state.active]
	connection, connected := state.connections[view.profile.ID]
	title := appLabel(c, "remote.host_not_selected")
	if selected {
		title = view.profile.Name
	}
	if selected && connected && d.window != nil {
		host := &state.host
		if host.view != state.active || host.client != connection.client || !host.nextRead.After(time.Now()) {
			d.refreshRemoteHost()
		}
		c.After(remoteHostRefreshInterval)
	}
	colors := paletteColors(c)
	ui.Column(c).FillWidth().MinWidth(0).Padding(8, 0).Gap(8).Children(func() {
		ui.Text(c, appLabel(c, "remote.host_hint")).Wrap().TextColor(colors.muted)
		settingsSectionHeading(c.Key("server-heading"), settingsLabel(c, "settings.section.server_status"))
		settingsLine(c.Key("settings-field-remote.status"), title).FillWidth().Padding(8, settingsFormInset)
		if !selected {
			settingsButton(c.Key("open-connections"), settingsLabel(c, "settings.remote_client")).OnClick(func() { d.selectSettingsPage("remote_client") })
		}

		host := state.host
		if host.view != state.active {
			return
		}
		if host.busy {
			d.remoteStatus(c)
		}
		if !host.checked.IsZero() {
			label := "remote.status_checked"
			if host.err != nil && !errors.Is(host.err, context.Canceled) {
				label = "remote.status_stale"
			}
			ui.Text(c.Key("remote-host-checked"), appLabel(c, label)+" · "+host.checked.Local().Format("15:04:05")).
				MinWidth(0).Wrap().TextColor(colors.muted)
		}
		if host.err != nil && !errors.Is(host.err, context.Canceled) {
			ui.Text(c, host.err.Error()).Wrap().TextColor(c.Theme().Danger)
		}
		if host.checked.IsZero() {
			return
		}
		if host.status.TransferPolicy != nil {
			ui.Column(c.Key("transfer-fields")).FillWidth().MinWidth(0).Children(func() { d.remoteTransferPolicySettings(c) })
		}
		settingsFlatButton(c.Key("advanced-status"), settingsLabel(c, "settings.server_advanced"), nil).
			Role(ui.RoleDisclosure).Expanded(state.host.detailsOpen).OnClick(func() { state.host.detailsOpen = !state.host.detailsOpen })
		if state.host.detailsOpen {
			d.remoteHostRows(c, host.status)
		}
	})
}

func (d *Desktop) remoteHostRows(c *ui.Context, status remote.HostStatus) {
	scan := "remote.disabled"
	if status.StartupScan {
		scan = "remote.enabled"
	}
	plugins := strings.Join(status.BackgroundPlugins, ", ")
	if plugins == "" {
		plugins = appLabel(c, "remote.auto_plugins")
	}
	for _, row := range []struct{ key, value string }{
		{"state_directory", status.StateDirectory},
		{"socket", status.Socket},
		{"startup_scan", appLabel(c, scan)},
		{"opened_workspaces", strconv.Itoa(status.OpenedWorkspaces)},
		{"background_plugins", plugins},
	} {
		ui.Row(c.Key("remote-host-" + row.key)).FillWidth().MinHeight(25).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, appLabel(c, "remote."+row.key)).Width(200).MinWidth(0).Shrink(0).Wrap()
			ui.Text(c, row.value).Grow(1).MinWidth(0).Wrap().TextColor(paletteColors(c).muted)
		})
	}
}

func (d *Desktop) refreshRemoteHost() {
	state := &d.remote
	active := state.active
	view, selected := state.views[active]
	connection, connected := state.connections[view.profile.ID]
	if d.closing || state.busy || !selected || !connected {
		return
	}
	if state.host.view != active {
		state.host = remoteHostState{view: active}
	}
	host := &state.host
	if host.client != connection.client {
		host.client = connection.client
		host.reading, host.busy = false, false
		host.change++
	}
	if host.reading || host.busy || d.pluginUI.settings.busy {
		return
	}
	host.reading = true
	host.nextRead = time.Now().Add(remoteHostRefreshInterval)
	change := host.change
	read := host.nextRead
	go func() {
		ctx, cancel := context.WithTimeout(d.context, 5*time.Second)
		defer cancel()
		result, err := connection.client.HostStatus(ctx)
		d.window.Update(func() {
			if d.closing || state.active != active || host.view != active || host.nextRead != read ||
				state.connections[view.profile.ID].client != connection.client {
				return
			}
			host.reading = false
			if change != host.change || host.busy {
				return
			}
			host.err = err
			if err == nil {
				if result.TransferPolicy != nil {
					host.syncTransferPolicy(*result.TransferPolicy, "", false)
				}
				host.status, host.checked = result, time.Now()
			}
		})
	}()
}

func (d *Desktop) remoteTransferPolicySettings(c *ui.Context) {
	host := &d.remote.host
	draft := &host.draft
	const mib = 1 << 20
	const kib = 1 << 10
	disabled := host.busy || d.remote.busy || d.closing || d.pluginUI.settings.busy
	form := c.Key("remote-transfer-policy")
	settingsActionRow(form.Key("actions"), func() {
		dirty := host.status.TransferPolicy != nil && *draft != *host.status.TransferPolicy
		settingsFlatButton(form.Key("discard"), settingsLabel(c, "settings.discard_changes"), nil).Disabled(disabled || !dirty).OnClick(func() { *draft = *host.status.TransferPolicy })
		settingsButton(form.Key("save"), appLabel(c, "remote.policy.save")).Disabled(disabled || !dirty || draft.Validate() != nil).OnClick(d.saveRemoteTransferPolicy)
	})
	settingsSectionHeading(form.Key("packing-heading"), settingsLabel(c, "settings.section.server_packing"))
	row := func(key string, control func(string)) {
		label := appLabel(c, "remote.policy."+key)
		d.settingsPropertyRow(form.Key(key), "remote_host", key, label, settingsLabel(c, "settings.hint.server."+key), func() { control(label) })
	}
	bytesField := func(key string, target *int64, unit, minimum, maximum, step float64) {
		amount := float64(*target) / unit
		row(key, func(label string) {
			ui.NumberInput(form.Key("value"), &amount, minimum/unit, maximum/unit, step).
				Width(settingsChoiceWidth(c)).MinWidth(0).Shrink(1).Label(label).Disabled(disabled).OnChange(func() {
				*target = int64(math.Round(amount * unit))
			})
		})
	}
	countField := func(key string, target *int, minimum, maximum float64) {
		amount := float64(*target)
		row(key, func(label string) {
			ui.NumberInput(form.Key("value"), &amount, minimum, maximum, 1).
				Width(settingsChoiceWidth(c)).MinWidth(0).Shrink(1).Label(label).Disabled(disabled).OnChange(func() {
				*target = int(math.Round(amount))
			})
		})
	}
	bytesField("compression_min", &draft.CompressionMinBytes, mib, 1, 1<<40, 1)
	bytesField("small_file_max", &draft.SmallFileMaxBytes, kib, 1, mib, 1)
	countField("batch_min", &draft.SmallBatchMinFiles, 2, 256)
	countField("batch_max", &draft.SmallBatchMaxFiles, 2, 256)
	countField("savings", &draft.CompressionMinSavingsPct, 1, 100)
	settingsSectionHeading(form.Key("limits-heading"), settingsLabel(c, "settings.section.server_limits"))
	bytesField("file_max", &draft.FileMaxBytes, mib, 1, 1<<40, 1)
	bytesField("archive_max", &draft.ArchiveMaxBytes, mib, 1024, 1<<40, 1)
	countField("comparison_max", &draft.ComparisonMaxEntries, 1, 10_000_000)
	bytesField("checkpoint", &draft.CheckpointBytes, mib, mib, 1<<30, 1)
	if err := draft.Validate(); err != nil {
		ui.Text(form.Key("invalid"), err.Error()).Wrap().TextColor(c.Theme().Danger)
	}
}

func (d *Desktop) saveRemoteTransferPolicy() {
	state := &d.remote
	host := &state.host
	view, selected := state.views[state.active]
	connection, connected := state.connections[view.profile.ID]
	if !selected || !connected || d.closing || host.busy || state.busy ||
		host.view != state.active || host.status.TransferPolicy == nil || host.draft.Validate() != nil {
		return
	}
	active, draft, revision := state.active, host.draft, host.status.PolicyRevision
	host.busy, host.err = true, nil
	host.change++
	d.remoteAction(func(ctx context.Context) func() {
		saved, err := connection.client.SetHostTransferPolicy(ctx, revision, draft)
		return func() {
			if state.active != active || state.host.view != active || state.connections[view.profile.ID].client != connection.client {
				return
			}
			state.host.busy, state.host.err = false, err
			if err == nil {
				state.host.status.TransferPolicy, state.host.draft, state.host.checked = &saved, saved, time.Now()
				state.host.status.PolicyRevision = saved.Revision()
			}
		}
	})
}
