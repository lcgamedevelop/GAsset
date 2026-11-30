package desktop

import (
	"path"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func (d *Desktop) folderContextMenu(c *ui.Context, surface ui.Element, pane *browser) {
	open := ui.Local(surface, "folder-context-menu", func() bool { return false })
	menu := ui.ContextMenuBase(c, surface, open)
	menu.Popup(func(panel ui.Element) {
		styleFileFolderMenu(c, panel)
		d.folderMenu(c, menu, pane)
	})
}

func styleFileFolderMenu(c *ui.Context, panel ui.Element) {
	width, height := c.Size()
	colors := paletteColors(c)
	const edgeMargin = 8
	panel.AttachEdgeMargin(edgeMargin).
		Width(min(240, max(1, width-2*edgeMargin))).MaxHeight(min(420, max(1, height-2*edgeMargin))).
		Padding(5).Radius(6).Background(colors.raised).Border(1, colors.divider).
		Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.18))
}

func (d *Desktop) styleFileFolderMenuRow(c *ui.Context, item ui.Element, label string, role, trailing string, enabled bool, command string) ui.Element {
	colors := paletteColors(c)
	item.Label(label).Disabled(!enabled).FillWidth().MinHeight(32).Padding(0, 10).
		Gap(10).AlignItems(ui.Center).Radius(6).Shrink(0)
	if enabled && item.Highlighted() {
		item.Background(colors.selected)
	}
	var hint string
	for _, chord := range currentChords(c, command) {
		if chord.Key != 0 {
			hint = chord.Label()
			item.KeyShortcuts(chord.Modifiers(), chord.Key)
			break
		}
	}
	item.Children(func() {
		d.applicationIcon(c, role, 16).PassThrough()
		ui.Text(c, label).SingleLine().TextColor(colors.text).Grow(1).MinWidth(0).Role(ui.RoleNone).PassThrough()
		if hint != "" {
			ui.Text(c, hint).SingleLine().TextColor(colors.muted).Shrink(0).Role(ui.RoleNone).PassThrough()
		}
		d.applicationIcon(c, trailing, 16).PassThrough()
	})
	return item
}

func (d *Desktop) fileFolderMenuItem(c *ui.Context, menu ui.MenuParts, id, label string, role string, enabled bool) bool {
	c.Key(id)
	return d.styleFileFolderMenuRow(c, menu.Item(), label, role, "", enabled, "").Clicked()
}

func (d *Desktop) fileFolderMenuCommand(c *ui.Context, menu ui.MenuParts, label, id string, role string, run func()) {
	c.Key(id)
	if d.styleFileFolderMenuRow(c, menu.Item(), filesLabel(c, label), role, "", run != nil, id).Clicked() && run != nil {
		run()
	}
}

func (d *Desktop) fileFolderMenuCheck(c *ui.Context, menu ui.MenuParts, id, label string, role string, enabled, checked bool) bool {
	mark := ""
	if checked {
		mark = "check"
	}
	c.Key(id)
	return d.styleFileFolderMenuRow(c, menu.CheckItem(checked), label, role, mark, enabled, "").Clicked()
}

func (d *Desktop) fileFolderSubmenu(c *ui.Context, menu ui.MenuParts, id, label string, role string, contents func()) {
	c.Key(id)
	item := d.styleFileFolderMenuRow(c, menu.SubmenuItem(), label, role, "right", true, "")
	menu.Submenu(item, func(panel ui.Element) {
		styleFileFolderMenu(c, panel)
		contents()
	})
}

func fileFolderMenuSeparator(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Margin(4).Shrink(0).Background(paletteColors(c).divider)
}

func (d *Desktop) folderMenu(c *ui.Context, menu ui.MenuParts, pane *browser) {
	pane.selected = -1
	pane.tree.selected = -1
	pane.clearFileSelection()
	d.focusFilePane(pane)
	session := d.paneSession(pane)
	command := func(label, id, icon string, entry library.Entry) {
		d.fileFolderMenuCommand(c, menu, label, id, icon, d.fileCommand(c, pane, id, entry))
	}
	command("file.create", "new_folder", "plus", library.Entry{})
	command("file.paste", "paste", "copy", library.Entry{})
	command("refresh", "refresh", "refresh", library.Entry{})
	if run := d.gitDirectoryCommand(pane, pane.place.RootID, pane.place.Directory); run != nil &&
		d.fileFolderMenuItem(c, menu, "git-add-project", gitLabel(c, "add_project"), "git", true) {
		run()
	}
	if pane.place.Mode == "Grid" || pane.place.Mode == fileColumnsMode {
		d.fileFolderSubmenu(c, menu, "sort", filesLabel(c, "sort"), "", func() {
			d.fileSortChoices(c, func(id, label string, checked bool) bool {
				return d.fileFolderMenuCheck(c, menu, id, label, "", true, checked)
			}, func() { fileFolderMenuSeparator(c) })
		})
	}
	if session == nil {
		return
	}

	fileFolderMenuSeparator(c)
	saved := d.pluginUI.settings.values
	value := saved
	label, role := "file.show_hidden", "visible"
	if value.ShowHidden {
		label, role = "file.hide_hidden", "hidden"
	}
	if d.fileFolderMenuCheck(c, menu, "show-hidden", filesLabel(c, label), role, !d.pluginUI.settings.busy, value.ShowHidden) {
		value.ShowHidden = !value.ShowHidden
		d.updateSettings(saved, value)
	}
	if d.fileFolderMenuItem(c, menu, "manage-ignores", filesLabel(c, "ignore.manage"), "settings", true) {
		d.openIgnoreSettings(pane)
	}
	if pane.kind == "" && !pane.allRoots {
		fileFolderMenuSeparator(c)
		command("file.copy.path", "copy_path", "link",
			library.Entry{RootID: pane.place.RootID, Relative: path.Clean(pane.place.Directory), Directory: true})
	}
	command("file.undo", "undo_file", "undo", library.Entry{})
	d.fileBlankPaneActions(c, menu, pane)
}

func (d *Desktop) fileBlankPaneActions(c *ui.Context, menu ui.MenuParts, pane *browser) {
	if pane.toolbarState.layout > explorerToolbarNarrow {
		return
	}
	fileFolderMenuSeparator(c)
	back, forward, up := d.filePaneNavigation(pane)
	d.fileFolderSubmenu(c, menu, "navigation", filesLabel(c, "toolbar.navigation"), "", func() {
		for _, action := range []struct {
			name, role, command string
			run                 func()
		}{{"path.back", "back", "back", back}, {"path.forward", "forward", "forward", forward}, {"path.up", "up", "parent", up}} {
			d.fileFolderMenuCommand(c, menu, action.name, action.command, action.role, action.run)
		}
	})
	layoutRole := ""
	for _, layout := range explorerLayouts {
		if pane.place.Mode == layout.id {
			layoutRole = layout.role
			break
		}
	}
	d.fileFolderSubmenu(c, menu, "layout", filesLabel(c, "layout"), layoutRole, func() {
		for _, layout := range explorerLayouts {
			if d.fileFolderMenuCheck(c, menu, layout.id, explorerToolbarLabel(c, layout.label), layout.role, true, pane.place.Mode == layout.id) {
				d.setFilePaneLayout(pane, layout.id)
			}
		}
	})
	if pane.toolbarState.layout == explorerToolbarMinimal && pane.kind == "" && !pane.allRoots {
		d.fileFolderSubmenu(c, menu, "mounts", filesLabel(c, "toolbar.mounts"), "folder", func() {
			workspace, _ := d.workspaceByID(pane.workspaceID)
			for _, root := range workspace.Roots {
				if d.fileFolderMenuCheck(c, menu, root.ID, root.Label(), "", true, root.ID == pane.place.RootID) {
					d.navigate(pane, root.ID, ".")
				}
			}
		})
		d.fileFolderMenuCommand(c, menu, "path.edit", "path", "edit", func() { d.beginPathEdit(c, pane) })
	}
}
