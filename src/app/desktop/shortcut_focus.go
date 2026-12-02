package desktop

import "github.com/egoist/mygo/ui"

type desktopShortcutFocus struct {
	sidebar  ui.Handle
	remote   ui.Handle
	returnTo *browser
	cycle    int
}

func (d *Desktop) bindDesktopShortcuts(c *ui.Context) {
	if d.closing || d.pluginUI.settings.shortcutEdit.open {
		return
	}
	if !d.terminalFocused(c) {
		bindShortcut(c, "settings", func() {
			if d.pluginUI.show {
				d.closeSettings()
				return
			}
			if pane := d.browser(); pane != nil && pane.focusScope.FocusWithin(c) {
				d.shortcutFocus.returnTo = pane
			} else {
				d.sidebarRestoreSettingsFocus = true
			}
			d.openSettings()
		})
		bindShortcut(c, "tasks", func() { d.tasks.show = true })
	}
	if d.pluginUI.show || d.preview.full {
		return
	}
	if direction := d.shortcutFocus.cycle; direction != 0 {
		d.shortcutFocus.cycle = 0
		d.cycleShortcutFocus(c, direction)
	}
	if !d.terminalFocused(c) {
		bindShortcut(c, "focus_next", func() { d.cycleShortcutFocus(c, 1) })
		bindShortcut(c, "focus_previous", func() { d.cycleShortcutFocus(c, -1) })
		bindShortcut(c, "terminal", d.toggleShortcutTerminal)
	}
}

func (d *Desktop) cycleShortcutFocus(c *ui.Context, direction int) {
	type region struct {
		handle *ui.Handle
		pane   *browser
	}
	var regions []region
	add := func(handle *ui.Handle, pane *browser) {
		if handle != nil {
			if element := c.Resolve(*handle); element.Valid() && !element.IsDisabled() {
				regions = append(regions, region{handle, pane})
			}
		}
	}
	add(&d.shortcutFocus.sidebar, nil)
	if d.remote.active != "" {
		add(&d.shortcutFocus.remote, nil)
	} else if group := d.filePanes[d.settings.Active]; group != nil {
		var addPanes func(*paneLayoutNode)
		addPanes = func(node *paneLayoutNode) {
			if node == nil {
				return
			}
			if pane := group.browsers[node.id]; pane != nil {
				add(pane.fileKeys.results, pane)
				return
			}
			addPanes(node.first)
			addPanes(node.second)
		}
		addPanes(group.layout.root)
	}
	if d.terminal.visible {
		add(&d.terminal.input, nil)
	}
	if len(regions) == 0 {
		return
	}
	current := -1
	for i, item := range regions {
		if item.handle.FocusWithin(c) || item.pane != nil && item.pane.focusScope.FocusWithin(c) {
			current = i
			break
		}
	}
	next := 0
	if current >= 0 {
		next = (current + direction + len(regions)) % len(regions)
	} else if direction < 0 {
		next = len(regions) - 1
	}
	target := regions[next]
	if target.pane != nil {
		d.focusFilePane(target.pane)
	}
	target.handle.Focus(c)
}

func (d *Desktop) fileToolbarShortcutActive(c *ui.Context, pane *browser) bool {
	if d.closing || d.terminalFocused(c) {
		return false
	}
	if group := d.filePanes[d.settings.Active]; group != nil {
		for _, candidate := range group.browsers {
			if candidate.focusScope.FocusWithin(c) {
				return candidate == pane
			}
		}
	}
	return d.browser() == pane
}

func (d *Desktop) toggleShortcutTerminal() {
	if d.terminal.visible {
		d.shortcutFocus.returnTo = d.browser()
	}
	d.toggleTerminal()
}

func (d *Desktop) terminalShortcut(mods ui.Modifiers, key ui.Key) bool {
	bindings := d.pluginUI.settings.values.Shortcuts
	switch {
	case d.terminal.sessionListOpen && mods == 0 && key == ui.KeyEscape:
		d.terminal.sessionListOpen = false
		d.terminal.focusSessionList = true
	case matchesShortcut(bindings.Chords("focus_next"), mods, key):
		d.shortcutFocus.cycle = 1
	case matchesShortcut(bindings.Chords("focus_previous"), mods, key):
		d.shortcutFocus.cycle = -1
	case matchesShortcut(bindings.Chords("terminal"), mods, key):
		d.toggleShortcutTerminal()
	default:
		return false
	}
	return true
}
