package desktop

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

type remotePluginState struct {
	connection *remote.Client
	details    automation.ProviderDetails
	loaded     bool
	busy       bool
	admin      bool
	pending    bool
	problem    error
	uninstall  bool
	remove     automation.ProviderInfo
}

func (d *Desktop) remotePluginList(c *ui.Context) {
	view := d.remote.views[d.remote.active]
	connection := d.remote.connections[view.profile.ID].client
	state := &d.remote.plugins
	if state.connection != connection {
		*state = remotePluginState{connection: connection}
	}
	t := func(key string) string { return settingsLabel(c, "settings."+key) }
	layout := pluginSettingsLayout(c)
	settingsLine(c, view.profile.Name).Bold().Margin(8, 0, 3)
	if !state.loaded && !state.busy && connection != nil && d.window != nil {
		d.remotePluginCommand("", nil)
	}
	if state.busy {
		ui.Text(c, t("remote_plugins_loading")).TextColor(paletteColors(c).muted)
	}
	if state.pending {
		ui.Text(c, t("plugin_cleanup_pending")).Wrap()
	}
	if state.problem != nil {
		ui.Text(c, state.problem.Error()).Wrap().TextColor(c.Theme().Danger)
	}
	if state.admin && len(state.details.Restorable) != 0 {
		settingsActionRow(c.Key("manage-plugin-packages"), func() {
			ui.MenuButton(c.Key("restore-bundled"), t("restore_builtin"), func(menu *ui.Menu) {
				for _, manifest := range state.details.Restorable {
					name := builtinPluginLabel(c.Locale(), manifest.ID, manifest.Name)
					if menu.Item(name).ID(manifest.ID).Disabled(state.busy || d.pluginUI.settings.busy).Chosen() {
						d.remotePluginCommand("restore_bundled_provider", map[string]string{"id": manifest.ID})
					}
				}
			}).MinWidth(0).Shrink(1).Clip().Tooltip(t("restore_builtin")).AlignItems(ui.Center).Justify(ui.Center)
		})
	}
	for _, provider := range state.details.Providers {
		row := c.Key(provider.Manifest.ID)
		d.pluginPackageRow(row, layout, plugins.Package{Manifest: provider.Manifest, Builtin: provider.Bundled}, func() {
			action := "enable"
			if provider.Enabled {
				action = "disable"
			}
			layout.button(row.Key("toggle-plugin"), 0, appLabel(c, "plugins."+action), nil, !state.admin || state.busy || d.pluginUI.settings.busy).OnClick(func() {
				d.remotePluginCommand("set_provider_enabled", automation.ProviderToggle{
					ID: provider.Manifest.ID, Generation: provider.Generation, Enabled: !provider.Enabled,
				})
			})
			if !provider.Bundled || provider.InstallationID != "" {
				layout.button(row.Key("remove-plugin"), 1, t("uninstall_plugin"), nil, !state.admin || state.busy || d.pluginUI.settings.busy).OnClick(func() {
					state.remove, state.uninstall = provider, true
				})
			} else {
				layout.empty(row.Key("remove-plugin-slot"), 1)
			}
		})
	}
	if state.uninstall {
		name := settingsPluginTitle(c.Locale(), plugins.Package{Manifest: state.remove.Manifest, Builtin: state.remove.Bundled})
		if ui.AlertDialog(c, &state.uninstall, t("uninstall_plugin_title"), fmt.Sprintf(t("uninstall_plugin_detail"), name, view.profile.Name),
			appLabel(c, "cancel"), t("uninstall_plugin")) == 1 {
			d.remotePluginCommand("remove_provider", automation.ProviderRequest{ID: state.remove.Manifest.ID, Generation: state.remove.Generation})
		}
	}
}

func (d *Desktop) remotePluginCommand(tool string, args any) {
	state := &d.remote.plugins
	client := state.connection
	active := d.remote.active
	if client == nil || d.closing || state.busy || d.pluginUI.settings.busy {
		return
	}
	state.busy, state.problem = true, nil
	go func() {
		ctx, cancel := context.WithTimeout(d.context, 80*time.Second)
		defer cancel()
		workspace := remote.Workspace{}
		var operationErr error
		var removal plugins.Removal
		if tool != "" {
			operationErr = client.CallTool(ctx, tool, workspace, args, &removal)
		}
		var details automation.ProviderDetails
		detailsErr := client.CallTool(ctx, "provider_details", workspace, struct{}{}, &details)
		tools, toolsErr := client.Tools(ctx, workspace)
		var admin bool
		for _, command := range tools {
			admin = admin || command.Name == "set_provider_enabled"
		}
		d.window.Update(func() {
			if d.closing || d.remote.active != active || state.connection != client {
				return
			}
			state.busy, state.loaded, state.admin = false, true, admin
			state.pending = state.pending || removal.CleanupPending
			if detailsErr == nil {
				state.details = details
				state.pending = len(details.PendingCleanup) > 0
			}
			switch {
			case operationErr != nil:
				state.problem = operationErr
			case detailsErr != nil:
				state.problem = detailsErr
			default:
				state.problem = toolsErr
			}
		})
	}()
}
