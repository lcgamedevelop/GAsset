package desktop

import (
	"context"
	"errors"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

var workspaceSettingsIcon = outlineIcon(`<path d="m12 3 10 5-10 5L2 8zM2 12l10 5 10-5M2 16l10 5 10-5"/>`)

type workspaceMountState struct {
	checking bool
	revision uint64
	status   map[library.Root]string
	err      error
}

func (state *workspaceMountState) clearStatus() {
	state.status = nil
	state.revision++
	state.checking = false
}

func (d *Desktop) workspaceSettings(c *ui.Context) {
	ui.Box(c).Height(8).Shrink(0)
	if d.workspaceMounts.status == nil && !d.workspaceMounts.checking && d.window != nil {
		d.checkWorkspaceMounts()
	}
	if d.workspaceMounts.err != nil {
		ui.Text(c, d.workspaceMounts.err.Error()).Wrap().TextColor(c.Theme().Danger)
	}
	disabled := d.closing || d.workspaceChange != nil
	width := settingsContentWidth(c)
	rename, selectWorkspace := appLabel(c, "workspace.rename"), appLabel(c, "workspace.select")
	bind, remove := appLabel(c, "workspace.mount"), appLabel(c, "workspace.remove")
	workspaces := newSettingsRecordLayout(c, width, nil,
		settingsButtonColumn(c, nil, rename), settingsButtonColumn(c, nil, selectWorkspace, bind), settingsButtonColumn(c, nil, remove))
	statuses := []string{workspaceMountStatus(c, "online", true), workspaceMountStatus(c, "offline", true), workspaceMountStatus(c, "unreadable", true)}
	mounts := newSettingsRecordLayout(c, width, statuses,
		settingsButtonColumn(c, folderIcon, appLabel(c, "workspace.root.open")),
		settingsButtonColumn(c, nil, appLabel(c, "workspace.root.bind"), appLabel(c, "workspace.root.rebind")),
		settingsButtonColumn(c, nil, appLabel(c, "workspace.root.unmount")))
	ui.Row(c.Key("workspace-actions")).FillWidth().Justify(ui.End).Padding(4, 4).Children(func() {
		settingsFlatButton(c.Key("workspace-settings-add"), appLabel(c, "workspace.add"), func() { d.applicationIcon(c, "plus", 16) }).
			Disabled(disabled).OnClick(d.beginAdd)
	})
	for _, workspace := range d.settings.Workspaces {
		ctx := c.Key(workspace.ID)
		session := d.readyWorkspaceSession(workspace.ID)
		ui.Column(ctx).FillWidth().Gap(4).Children(func() {
			workspaces.row(ctx.Key("workspace"), 32, "", func() {
				settingsLine(ctx, workspace.Name)
			}, func() {
				workspaces.button(ctx.Key("workspace-rename"), 0, rename, nil, disabled).
					OnClick(func() { d.beginRename(workspace) })
				if session == nil {
					workspaces.button(ctx.Key("workspace-select"), 1, selectWorkspace, nil, disabled).
						OnClick(func() {
							if workspace.ID == d.settings.Active {
								d.activate(workspace.ID)
							} else {
								d.selectWorkspace(workspace.ID)
							}
						})
				} else {
					workspaces.button(ctx.Key("workspace-mount"), 1, bind, nil, disabled).
						OnClick(func() { d.chooseWorkspaceMount(session, "") })
				}
				workspaces.button(ctx.Key("workspace-remove"), 2, remove, nil, disabled).
					OnClick(func() { d.removeTarget, d.removeOpen = workspace.ID, true })
			})
			if session != nil {
				for _, root := range workspace.Roots {
					d.workspaceMountRow(ctx.Key(root.ID), mounts, session, root, root.Label(), disabled)
				}
				for _, root := range workspace.DetachedRoots {
					d.workspaceMountRow(ctx.Key(root.ID), mounts, session, library.Root{ID: root.ID}, root.Name, disabled)
				}
			}
			ui.Box(ctx).FillWidth().Height(1).Background(paletteColors(c).divider)
		})
	}

}

func workspaceMountStatus(c *ui.Context, status string, current bool) string {
	if status == "" {
		return ""
	}
	label := appLabel(c, "workspace.root."+status)
	if current {
		label = appLabel(c, "workspace.root.current") + " · " + label
	}
	return label
}

func (d *Desktop) workspaceMountRow(c *ui.Context, layout settingsRecordLayout, session *library.Session, root library.Root, name string, disabled bool) {
	status := "offline"
	if root.Path != "" {
		status = d.workspaceMounts.status[root]
	}
	pane := d.browser()
	current := pane != nil && pane.workspaceID == session.Workspace.ID && pane.place.RootID == root.ID
	layout.row(c, 50, workspaceMountStatus(c, status, current), func() {
		ui.Column(c).FillWidth().MinWidth(0).Padding(0, 0, 0, 8).Gap(2).Children(func() {
			settingsLine(c, name)
			if root.Path != "" {
				settingsLine(c, root.Path).FontSize(12 * settingsScale(c)).TextColor(c.Theme().TextMuted)
			}
		})
	}, func() {
		if status == "online" {
			layout.button(c.Key("workspace-root-open"), 0, appLabel(c, "workspace.root.open"), func() {
				d.applicationIcon(c, "folder", 16).PassThrough()
			}, disabled).
				OnClick(func() { d.openWorkspaceFolder(session, root) })
		} else {
			layout.empty(c.Key("workspace-root-open-slot"), 0)
		}
		label := "workspace.root.rebind"
		if root.Path == "" {
			label = "workspace.root.bind"
		}
		layout.button(c.Key("workspace-root-rebind"), 1, appLabel(c, label), nil, disabled).
			OnClick(func() { d.chooseWorkspaceMount(session, root.ID) })
		if root.Path != "" {
			layout.button(c.Key("workspace-root-unmount"), 2, appLabel(c, "workspace.root.unmount"), nil, disabled).
				OnClick(func() { d.changeWorkspaceMount(session, library.MountChange{RootID: root.ID}) })
		} else {
			layout.empty(c.Key("workspace-root-unmount-slot"), 2)
		}
	})
}

func (d *Desktop) checkWorkspaceMounts() {
	state := &d.workspaceMounts
	state.checking = true
	revision, workspaces := state.revision, d.settings.Workspaces
	go func() {
		status := make(map[library.Root]string)
		for _, workspace := range workspaces {
			for _, root := range workspace.Roots {
				handle, err := os.OpenRoot(root.Path)
				switch {
				case err == nil:
					_ = handle.Close()
					status[root] = "online"
				case errors.Is(err, os.ErrNotExist):
					status[root] = "offline"
				default:
					status[root] = "unreadable"
				}
			}
		}
		d.window.Update(func() {
			if !d.closing && state.revision == revision {
				state.status, state.checking = status, false
			}
		})
	}()
}

func (d *Desktop) openWorkspaceFolder(session *library.Session, root library.Root) {
	if d.readyWorkspaceSession(session.Workspace.ID) != session {
		return
	}
	go func() {
		folder, err := root.Resolve(".")
		if err == nil && session.Context.Err() == nil {
			err = mygo.Shell.OpenPath(folder)
		}
		if err != nil {
			d.window.Update(func() { d.workspaceMounts.err = err })
		}
	}()
}

func (d *Desktop) chooseWorkspaceMount(session *library.Session, rootID string) {
	if d.workspaceChange != nil || d.readyWorkspaceSession(session.Workspace.ID) != session {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: d.window, Title: surfaceLabel(mygo.App.Locale(), "gasset.app.workspace.path"), Directory: true,
		})
		d.window.Update(func() {
			if err != nil {
				d.workspaceMounts.err = err
			} else if len(paths) > 0 {
				d.changeWorkspaceMount(session, library.MountChange{RootID: rootID, Path: paths[0]})
			}
		})
	}()
}

func (d *Desktop) changeWorkspaceMount(session *library.Session, request library.MountChange) {
	d.submitWorkspaceMount(d.context, session, request, func(_ library.MountReceipt, finish func(), err error) {
		if finish != nil {
			go finish()
		} else if err != nil {
			d.workspaceMounts.err = err
		}
	})
}

func (d *Desktop) changeMountFromAutomation(ctx context.Context, session *library.Session, request library.MountChange) (library.MountReceipt, func(), error) {
	type result struct {
		receipt library.MountReceipt
		finish  func()
		err     error
	}
	reply := make(chan result)
	d.window.Update(func() {
		d.submitWorkspaceMount(ctx, session, request, func(receipt library.MountReceipt, finish func(), err error) {
			select {
			case reply <- result{receipt, finish, err}:
			case <-ctx.Done():
				if finish != nil {
					go finish()
				}
			}
		})
	})
	select {
	case value := <-reply:
		return value.receipt, value.finish, value.err
	case <-ctx.Done():
		return library.MountReceipt{}, nil, ctx.Err()
	}
}

func (d *Desktop) submitWorkspaceMount(ctx context.Context, session *library.Session, request library.MountChange,
	result func(library.MountReceipt, func(), error)) {
	id := session.Workspace.ID
	if d.closing || d.workspaceChange != nil || d.readyWorkspaceSession(id) != session || ctx.Err() != nil {
		result(library.MountReceipt{}, nil, errors.New("workspace session is no longer available"))
		return
	}
	open, client := d.sessions[id], d.automation.clients[id]
	done := make(chan struct{})
	d.workspaceChange, d.retiringWorkspace, d.workspaceMounts.err = done, id, nil
	go func() {
		d.flushPaneLayouts()
		receipt, err := d.store.ChangeMount(ctx, session.Workspace, request)
		result(receipt, func() {
			defer close(done)
			if receipt.Changed {
				if client != nil {
					_ = client.Close()
				}
				open.cancel()
				<-open.done
				if open.stopChanges != nil {
					open.stopChanges()
				}
				err = errors.Join(err, d.runtime.CloseWorkspace(id))
			}
			settings := d.store.Snapshot()
			d.window.Update(func() {
				d.workspaceChange, d.retiringWorkspace, d.workspaceMounts.err = nil, "", err
				if d.closing {
					return
				}
				d.settings = settings
				if !receipt.Changed {
					d.showSession(id, open)
					return
				}
				delete(d.sessions, id)
				delete(d.automation.clients, id)
				d.workspaceMounts.clearStatus()
				d.reopenWorkspaceMounts(id, request, receipt.RootID)
			})
		}, err)
	}()
}

func (d *Desktop) reopenWorkspaceMounts(id string, request library.MountChange, rootID string) {
	workspace, ok := d.workspaceByID(id)
	if !ok {
		return
	}
	for owner, group := range d.filePanes {
		changed := false
		for _, pane := range group.browsers {
			if pane.workspaceID != id {
				continue
			}
			place := pane.place
			switch {
			case request.Select && owner == id && pane == group.first():
				place.RootID = rootID
			case place.RootID == "" || place.RootID == rootID && request.Path == "":
				place.RootID = ""
				if len(workspace.Roots) > 0 {
					place.RootID = workspace.Roots[0].ID
				}
			case place.RootID != request.RootID:
				continue
			}
			place.Directory = "."
			d.replacePaneAt(group, pane, id, place)
			changed = true
		}
		if changed {
			d.savePaneLayout(owner, group)
		}
	}
	if d.preview.session != nil && d.preview.session.Workspace.ID == id {
		d.closePreview()
	}
	if d.settings.Active == workspace.ID {
		d.activate(workspace.ID)
	} else {
		d.requestWorkspaceSession(workspace.ID)
	}
}
