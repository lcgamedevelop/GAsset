package desktop

import (
	"context"
	"encoding/json"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type automationPermissions struct{ writes, mounts, administration bool }

type automationState struct {
	permissionWorkspace string
	permissionDrafts    map[string]automationPermissions
	revoke              bool
	revokeWorkspace     string
	busy                bool
	writes              bool
	manageMounts        bool
	administration      bool
	clients             map[string]*automation.Server
}

func (d *Desktop) automationView(c *ui.Context) {
	if d.remote.active != "" {
		d.settingsUnavailable(c, "settings.automation_remote")
		return
	}
	session := d.session
	if session == nil {
		ui.Text(c, appLabel(c, "automation.open_workspace")).Wrap()
		return
	}
	d.automation.selectPermissionWorkspace(session.Workspace.ID)
	ui.Column(c).FillWidth().MinWidth(0).Gap(8).Children(func() {
		settingsSectionHeading(c.Key("mcp-heading"), settingsLabel(c, "settings.local_mcp"))
		if workspace, ok := d.workspaceByID(session.Workspace.ID); ok {
			settingsLine(c, workspace.Name)
		}
		client := d.automation.clients[session.Workspace.ID]
		if client != nil {
			ui.Text(c, client.Grant.Endpoint).MinWidth(0).Wrap().Selectable()
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				settingsPrimaryButton(c.Key("copy-automation-configuration"), appLabel(c, "automation.copy_configuration")).OnClick(func() {
					config, err := json.MarshalIndent(map[string]any{
						"url":     client.Grant.Endpoint,
						"headers": map[string]string{"Authorization": "Bearer " + client.Grant.Token},
					}, "", "  ")
					d.report(err)
					if err == nil {
						mygo.Clipboard.WriteText(string(config))
					}
				})
				settingsButton(c.Key("revoke-automation"), appLabel(c, "automation.revoke_access")).OnClick(func() {
					d.automation.revoke, d.automation.revokeWorkspace = true, session.Workspace.ID
				})
			})
			return
		}
		for _, permission := range []struct {
			key      string
			value    *bool
			disabled bool
		}{
			{"allow_file_changes", &d.automation.writes, d.automation.busy},
			{"allow_mount_changes", &d.automation.manageMounts, d.automation.busy || !d.automation.writes},
			{"allow_administration", &d.automation.administration, d.automation.busy},
		} {
			label := appLabel(c, "automation."+permission.key)
			d.settingsPropertyRow(c.Key(permission.key), "automation", permission.key, label, "", func() {
				ui.Checkbox(c.Key("value"), permission.value, "").Label(label).Disabled(permission.disabled).OnChange(func() {
					if !d.automation.writes {
						d.automation.manageMounts = false
					}
				})
			})
		}
		settingsPrimaryButton(c.Key("enable-automation"), appLabel(c, "automation.enable")).AlignSelf(ui.Start).
			Disabled(d.automation.busy).OnClick(d.enableAutomation)
	})
	if d.automation.revoke && ui.AlertDialog(c, &d.automation.revoke, appLabel(c, "automation.revoke_access"),
		settingsLabel(c, "settings.revoke_mcp_hint"), appLabel(c, "cancel"), appLabel(c, "automation.revoke_access")) == 1 {
		id := d.automation.revokeWorkspace
		if client := d.automation.clients[id]; client != nil {
			delete(d.automation.clients, id)
			go client.Close()
		}
	}
}

func (state *automationState) selectPermissionWorkspace(id string) {
	if state.permissionWorkspace == id {
		return
	}
	if state.permissionDrafts == nil {
		state.permissionDrafts = make(map[string]automationPermissions)
	}
	if state.permissionWorkspace != "" {
		state.permissionDrafts[state.permissionWorkspace] = automationPermissions{state.writes, state.manageMounts, state.administration}
	}
	value := state.permissionDrafts[id]
	state.permissionWorkspace = id
	state.writes, state.manageMounts, state.administration = value.writes, value.mounts, value.administration
}

func (d *Desktop) enableAutomation() {
	session := d.session
	if session == nil || d.automation.busy {
		return
	}
	d.automation.busy = true
	writes := d.automation.writes
	manageMounts := writes && d.automation.manageMounts
	administration := d.automation.administration
	options := desktopAutomationOptions(d.runtime, d)
	options.Administration = administration
	go func() {
		options.WorkspaceTools = func(server *mcp.Server, session *library.Session, files *library.Files,
			providers *plugins.Host, writes bool) func() {
			d.registerPaletteTools(server, session, administration)
			workspace := builtin.WorkspaceTools(d.runtime.Renderer, d.runtime.Documents)(server, session, files, providers, writes)
			diagrams := d.registerDiagramViewTools(server, session, providers, writes)
			artboards := d.registerArtboardViewTools(server, session, providers, writes)
			history := d.registerDocumentHistoryTools(server, session, administration)
			return func() {
				workspace()
				diagrams()
				artboards()
				history()
			}
		}
		options.FileClipboard = func(ctx context.Context, generation string, action automation.FileClipboardAction, entry library.Entry) error {
			return d.fileClipboardFromAutomation(ctx, session, generation, action, entry)
		}
		if manageMounts {
			options.ChangeMount = func(ctx context.Context, request library.MountChange) (library.MountReceipt, func(), error) {
				return d.changeMountFromAutomation(ctx, session, request)
			}
		}
		server, err := automation.StartWith(session, d.files, d.providers, writes, options)
		d.window.Update(func() {
			d.automation.busy = false
			d.report(err)
			if err != nil {
				return
			}
			if d.closing || session.Context.Err() != nil {
				go server.Close()
				return
			}
			if d.automation.clients == nil {
				d.automation.clients = make(map[string]*automation.Server)
			}
			d.automation.clients[session.Workspace.ID] = server
		})
	}()
}
