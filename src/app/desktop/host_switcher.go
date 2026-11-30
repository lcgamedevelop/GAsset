package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

var (
	localHostIcon         = outlineIcon(`<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M12 17v4m-4 0h8"/>`)
	remoteHostIcon        = outlineIcon(`<path d="M7 18h11a3.5 3.5 0 0 0 .1-7 6 6 0 0 0-11.4-1.8A4.4 4.4 0 0 0 7 18Z"/>`)
	localHostMenuIcon, _  = mygo.NewMenuIconSVG(localHostIcon, true)
	remoteHostMenuIcon, _ = mygo.NewMenuIconSVG(remoteHostIcon, true)
)

func (d *Desktop) hostSwitcher(c *ui.Context) ui.Element {
	title, artwork, ink := appLabel(c, "local"), localHostIcon, c.Theme().TextMuted
	if view, ok := d.remote.views[d.remote.active]; ok {
		title, artwork, ink = view.profile.Name, remoteHostIcon, tealIconAccent.ink(c)
	}
	button := shellRowWithColor(c, "", artwork, false, ink).Size(sidebarButtonSize, sidebarButtonSize).
		Shrink(0).Padding(0).Justify(ui.Center).Label(title).Tooltip(title).Disabled(d.closing).Radius(5)
	return button.PopoverMenuButton(func(menu *ui.Menu) {
		d.remoteLocations(c, menu)
	}, ui.PopoverMenuButtonOptions{At: ui.AnchorTopStart, Self: ui.AnchorBottomStart})
}

func (d *Desktop) remoteLocations(c *ui.Context, menu *ui.Menu) {
	state := &d.remote
	active, onRemote := state.views[state.active]
	localDisabled := d.closing || d.workspaceChange != nil
	menu.MaxWidth(306)
	local := appLabel(c, "local")
	if len(d.settings.Workspaces) == 0 {
		if menu.Item(local).ID("local-host").Icon(localHostMenuIcon).
			Checked(!onRemote).Disabled(localDisabled || !onRemote && state.busy).Chosen() {
			d.selectWorkspace(d.settings.Active)
		}
	} else {
		item := menu.Submenu(local, func(menu *ui.Menu) {
			for _, workspace := range d.settings.Workspaces {
				if menu.Item(workspace.Name).ID(workspace.ID).Disabled(localDisabled).
					Checked(!onRemote && workspace.ID == d.settings.Active).Chosen() {
					d.selectWorkspace(workspace.ID)
				}
			}
		}).ID("local-host").Icon(localHostMenuIcon).Disabled(localDisabled)
		if !onRemote {
			item.Trailing(appLabel(c, "remote.switcher.current"))
		}
	}
	if len(state.profiles) > 0 {
		menu.Separator()
	}
	for _, profile := range state.profiles {
		item := menu.Submenu(profile.Name, func(menu *ui.Menu) {
			d.remoteServerMenu(c, menu, profile)
		}).ID(profile.ID).Icon(remoteHostMenuIcon).Tooltip(profile.Name)
		if onRemote && profile.ID == active.profile.ID {
			item.Trailing(appLabel(c, "remote.switcher.current"))
		}
	}
	menu.Separator()
	if menu.Item(appLabel(c, "remote.add")).ID("remote-add").Chosen() {
		d.window.Update(func() { d.openRemoteProfileSettings(remote.Profile{}) })
	}
}

func (d *Desktop) remoteServerMenu(c *ui.Context, menu *ui.Menu, profile remote.Profile) {
	state := &d.remote
	connection, connected := state.connections[profile.ID]
	if profile.NeedsKey() {
		if menu.Item(appLabel(c, "remote.key_required")).ID("remote-setup").Disabled(state.busy).Chosen() {
			d.window.Update(func() { d.openRemoteProfileSettings(profile) })
		}
		return
	}
	label := "remote.connect"
	if connected {
		label = "remote.refresh"
	}
	if menu.Item(appLabel(c, label)).ID("remote-connect").Disabled(state.busy).Chosen() {
		d.window.Update(func() { d.connectRemoteProfile(profile) })
	}
	if connected && menu.Item(appLabel(c, "remote.disconnect")).ID("remote-disconnect").Chosen() {
		d.window.Update(func() { d.disconnectRemote(profile.ID) })
	}
	for _, workspace := range connection.workspaces {
		key := remoteViewKey(profile, workspace)
		if menu.Item(workspace.Name).ID(key).Disabled(state.busy).Checked(state.active == key).Chosen() {
			d.window.Update(func() { d.openRemoteWorkspace(profile, workspace) })
		}
	}
}
