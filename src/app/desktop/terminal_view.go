package desktop

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

var (
	terminalIcon      = outlineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>`)
	terminalRightIcon = outlineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M15 4v16"/>`)
	terminalBelowIcon = outlineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 14h18"/>`)
	terminalStopIcon  = outlineIcon(`<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M9 9l6 6m0-6-6 6"/>`)
)

const terminalToolbarActionsWidth = 122

func (d *Desktop) terminalPosition() string {
	if d.terminal.position != "" {
		return d.terminal.position
	}
	return d.pluginUI.settings.values.Terminal.Position
}

func (d *Desktop) workspaceRegion(c *ui.Context, theme *ui.Theme, width, height float32) {
	dock := &d.terminal
	if !dock.visible {
		d.workspacePage(c, theme, width, height)
		return
	}
	right := d.terminalPosition() == preferences.TerminalRight
	share, defaultShare, minimum, length := &dock.belowShare, float32(0.68), float32(116), height
	if right {
		share, defaultShare, minimum, length = &dock.rightShare, 0.62, 216, width
	}
	if *share == 0 {
		*share = defaultShare
	}
	available := max(0, length-paneDividerWidth)
	minimum = min(minimum, available/2)
	first := min(max(available*(*share), minimum), available-minimum)
	var split ui.Element
	if right {
		split = ui.Split(c.Key("workspace-terminal-right"), &first,
			func() { d.workspacePage(c, theme, first, height) },
			func() { d.terminalPanel(c, theme, true, available-first) })
	} else {
		split = ui.SplitVertical(c.Key("workspace-terminal-below"), &first,
			func() { d.workspacePage(c, theme, width, first) },
			func() { d.terminalPanel(c, theme, false, width) })
	}
	split.Fill().MinWidth(0).MinHeight(0).SplitReset(min(max(available*defaultShare, minimum), available-minimum)).
		OnChange(func() {
			if available > 0 {
				*share = min(max(first, minimum), available-minimum) / available
			}
		})
}

func (d *Desktop) terminalToggle(c *ui.Context) {
	key := "terminal.show"
	if d.terminal.visible {
		key = "terminal.hide"
	}
	label := appLabel(c, key)
	shortcutTooltip(c, d.terminalToolButton(c, "toggle-terminal", label, "settings.terminal", nil, d.terminal.visible, d.closing), label, "terminal").
		Size(sidebarButtonSize, sidebarButtonSize).OnClick(d.toggleTerminal)
}

func (d *Desktop) terminalPanel(c *ui.Context, theme *ui.Theme, right bool, width float32) {
	dock := &d.terminal
	active := dock.active
	ui.Themed(c.Key("terminal-panel"), theme).Fill().MinWidth(0).MinHeight(0).Label(appLabel(c, "terminal.panel")).
		Background(paletteColors(c).surface).Children(func() {
		toolbar := ui.Row(c.Key("terminal-toolbar")).FillWidth().Shrink(0).Padding(0, 4).Gap(2).
			AlignItems(ui.Center).Background(paletteColors(c).raised)
		if width < terminalToolbarActionsWidth {
			toolbar.MinHeight(32).Wrap()
		} else {
			toolbar.Height(32)
		}
		toolbar.Children(func() {
			d.terminalTabs(c, active, width)
			atLimit := len(dock.sessions) >= terminalSessionLimit
			addLabel := appLabel(c, "terminal.new")
			if atLimit {
				addLabel = fmt.Sprintf(appLabel(c, "terminal.limit"), terminalSessionLimit)
			}
			d.terminalToolButton(c, "add-terminal", addLabel, "plus", nil, false, atLimit || d.closing).
				OnClick(d.startTerminal)
			if d.localMCP != nil || d.remote.active != "" {
				label := appLabel(c, "terminal.new_mcp")
				ui.Button(c.Key("add-mcp-terminal"), "MCP").Label(label).Tooltip(label).Height(26).Shrink(0).
					Disabled(atLimit || d.closing).OnClick(d.startMCPTerminal)
			}
			d.terminalToolButton(c, "close-terminal-session", appLabel(c, "terminal.close"), "close", terminalStopIcon, false, active == nil || d.closing).
				OnClick(func() { d.closeTerminal(active) })
			destination, role, icon := preferences.TerminalRight, "split", terminalRightIcon
			if right {
				destination, role, icon = preferences.TerminalBelow, "horizontal", terminalBelowIcon
			}
			d.terminalToolButton(c, "place-terminal", appLabel(c, "terminal.place."+destination), role, icon, false, d.closing).
				OnClick(func() { dock.position = destination })
			d.terminalToolButton(c, "hide-terminal", appLabel(c, "terminal.hide"), "close", nil, false, d.closing).
				OnClick(d.toggleTerminal)
		})
		switch {
		case active == nil:
			terminalMessage(c, "terminal.empty", nil)
		case active.err != nil:
			terminalMessage(c, "terminal.failed", active.err)
		case active.term == nil:
			terminalMessage(c, "terminal.starting", nil)
		default:
			key := "terminal-input-" + strconv.FormatUint(active.id, 10)
			terminal.View(c.Key(key), active.term).FillWidth().Grow(1).MinWidth(0).MinHeight(0).
				Bind(&dock.input).Label(appLabel(c, "terminal.input"))
			if dock.focusInput {
				dock.input.Focus(c)
				dock.focusInput = false
			}
		}
	})
}

func (d *Desktop) terminalTabs(c *ui.Context, active *terminalSession, width float32) {
	sessions := d.terminal.sessions
	tabTitle := func(session *terminalSession) string {
		label := "terminal.tab"
		if session.mcp {
			label = "terminal.mcp_tab"
		}
		return fmt.Sprintf(appLabel(c, label), session.id)
	}
	selectSession := func(session *terminalSession) {
		d.terminal.active, d.terminal.focusInput = session, true
	}
	tabsWidth := float32(terminalToolbarActionsWidth)
	for _, session := range sessions {
		textWidth, _ := c.MeasureText(0, ui.Span{Text: tabTitle(session), Size: c.Theme().FontSize})
		tabsWidth += textWidth + 14
	}
	if active != nil && len(sessions) > 1 && width < tabsWidth {
		shellRow(c.Key("terminal-session-list"), tabTitle(active), settingsChoiceIcon, false).Height(26).Radius(4).
			Grow(1).MinWidth(0).Label(appLabel(c, "terminal.sessions")).Tooltip(tabTitle(active)).
			PopoverMenuButton(func(menu *ui.Menu) {
				for _, session := range sessions {
					if menu.Item(tabTitle(session)).ID(strconv.FormatUint(session.id, 10)).Checked(session == active).Chosen() {
						selectSession(session)
					}
				}
			})
		return
	}
	ui.Row(c.Key("terminal-tabs")).Grow(1).MinWidth(0).Height(28).AlignItems(ui.Center).Gap(2).Clip().Children(func() {
		for _, session := range sessions {
			title := tabTitle(session)
			tip := title
			if session.dir != "" {
				tip += "\n" + session.dir
			}
			shellRow(c.Key(strconv.FormatUint(session.id, 10)), title, nil, active == session).Height(26).
				Radius(4).Shrink(0).Justify(ui.Center).Tooltip(tip).OnClick(func() { selectSession(session) })
		}
	})
}

func terminalMessage(c *ui.Context, key string, err error) {
	ui.Column(c.Key(key)).FillWidth().Grow(1).MinHeight(0).Padding(10).Gap(4).Children(func() {
		ui.Text(c, appLabel(c, key)).TextColor(c.Theme().TextMuted).Wrap()
		if err != nil {
			ui.Text(c, err.Error()).Wrap()
		}
	})
}

func (d *Desktop) terminalToolButton(c *ui.Context, key, label, role string, variant *ui.SVG, selected, disabled bool) ui.Element {
	return shellRowWithIcon(c.Key(key), "", selected, c.Theme().Text, func() {
		drawApplicationIcon(c, d.customIcons(), role, variant, 16)
	}).Size(26, 26).Padding(0).Shrink(0).Radius(4).
		Justify(ui.Center).Label(label).Tooltip(label).Disabled(disabled)
}
