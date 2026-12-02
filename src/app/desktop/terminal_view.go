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
)

const (
	terminalHeaderHeight        = 32
	terminalToolbarPadding      = 4
	terminalControlGap          = 2
	terminalToolSize            = 26
	terminalTabCloseWidth       = 22
	terminalTabMinimumWidth     = 110
	terminalTabLabelPadding     = 8
	terminalSessionRowHeight    = 30
	terminalToolbarActionsWidth = 3*terminalToolSize + 2*terminalControlGap
)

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
			func() { d.terminalPanel(c, theme, true, available-first, height) })
	} else {
		split = ui.SplitVertical(c.Key("workspace-terminal-below"), &first,
			func() { d.workspacePage(c, theme, width, first) },
			func() { d.terminalPanel(c, theme, false, width, available-first) })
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

func (d *Desktop) terminalPanel(c *ui.Context, theme *ui.Theme, right bool, width, height float32) {
	dock := &d.terminal
	active := dock.active
	contentWidth := max(0, width-2*terminalToolbarPadding)
	tabsWidth := max(0, contentWidth-terminalToolbarActionsWidth-terminalControlGap)
	standardTabWidth := terminalTabWidth(c, terminalTabTitle(c, 1)) + terminalTabWidth(c, terminalTabTitle(c, 2)) + terminalControlGap
	listWidth := min(190, max(terminalTabMinimumWidth, contentWidth-16))
	wide := tabsWidth >= standardTabWidth
	actionsWidth := min(contentWidth, float32(terminalToolbarActionsWidth))
	wrap := active != nil && tabsWidth < terminalTabMinimumWidth
	if wrap {
		tabsWidth, actionsWidth = contentWidth, contentWidth
	}
	ui.Themed(c.Key("terminal-panel"), theme).Fill().MinWidth(0).MinHeight(0).Label(appLabel(c, "terminal.panel")).
		Background(paletteColors(c).surface).Children(func() {
		toolbar := ui.Row(c.Key("terminal-toolbar")).FillWidth().Shrink(0).Padding(0, terminalToolbarPadding).
			Gap(terminalControlGap).MinHeight(terminalHeaderHeight).AlignItems(ui.Start).
			Background(paletteColors(c).raised)
		if wrap {
			toolbar.Wrap()
		}
		toolbar.Children(func() {
			d.terminalTabs(c, active, tabsWidth, listWidth, height, wide)
			d.terminalActions(c, right, actionsWidth)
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

func (d *Desktop) terminalActions(c *ui.Context, right bool, width float32) {
	dock := &d.terminal
	actions := ui.Row(c.Key("terminal-actions")).Width(width).MinHeight(terminalHeaderHeight).Shrink(0).
		Gap(terminalControlGap).AlignItems(ui.Center).Justify(ui.End)
	if width < terminalToolbarActionsWidth {
		actions.Wrap()
	}
	actions.Children(func() {
		atLimit := len(dock.sessions) >= terminalSessionLimit
		addLabel := appLabel(c, "terminal.new")
		if atLimit {
			addLabel = fmt.Sprintf(appLabel(c, "terminal.limit"), terminalSessionLimit)
		}
		add := d.terminalToolButton(c, "add-terminal", addLabel, "plus", nil, false, atLimit || d.closing).
			OnClick(d.startTerminal)
		if dock.focusAdd {
			add.Focus()
			dock.focusAdd = false
		}
		destination, role, icon, hideRole := preferences.TerminalRight, "split", terminalRightIcon, "down"
		if right {
			destination, role, icon, hideRole = preferences.TerminalBelow, "horizontal", terminalBelowIcon, "right"
		}
		d.terminalToolButton(c, "place-terminal", appLabel(c, "terminal.place."+destination), role, icon, false, d.closing).
			OnClick(func() { dock.position = destination })
		d.terminalToolButton(c, "hide-terminal", appLabel(c, "terminal.hide"), hideRole, nil, false, d.closing).
			OnClick(d.toggleTerminal)
	})
}

func terminalTabTitle(c *ui.Context, id uint64) string {
	return fmt.Sprintf(appLabel(c, "terminal.tab"), id)
}

func terminalTabWidth(c *ui.Context, title string) float32 {
	textWidth, _ := c.MeasureText(0, ui.Span{Text: title, Size: c.Theme().FontSize})
	return max(terminalTabMinimumWidth, textWidth+2*terminalTabLabelPadding+terminalTabCloseWidth)
}

func (d *Desktop) terminalTabs(c *ui.Context, active *terminalSession, width, listWidth, height float32, wide bool) {
	dock := &d.terminal
	if wide != dock.wideTabs {
		dock.wideTabs = wide
		dock.sessionListOpen, dock.focusSessionList = false, false
		dock.wideFocus = terminalTabFocus{}
		if wide && active != nil {
			dock.tabToReveal = active.id
		}
	}
	if active == nil {
		if width > 0 {
			ui.Row(c.Key("terminal-tabs-empty")).Width(width).Height(terminalHeaderHeight).Shrink(0)
		}
		return
	}
	if wide {
		d.terminalWideTabs(c, width)
		return
	}
	ui.Row(c.Key("terminal-compact-tabs")).Width(width).Height(terminalHeaderHeight).Shrink(0).AlignItems(ui.Center).Children(func() {
		hasList := len(dock.sessions) > 1
		_, title, _ := d.terminalTab(c.Key(active.id), active, width, terminalToolSize, hasList)
		if dock.focusTab == active.id {
			title.Focus()
			dock.focusTab = 0
		}
		if hasList {
			d.terminalSessionList(c, title, listWidth, height)
		}
	})
}

func (d *Desktop) terminalWideTabs(c *ui.Context, width float32) {
	dock := &d.terminal
	var tabWidths [terminalSessionLimit]float32
	totalWidth := float32((len(dock.sessions) - 1) * terminalControlGap)
	for index, session := range dock.sessions {
		tabWidths[index] = terminalTabWidth(c, terminalTabTitle(c, session.id))
		totalWidth += tabWidths[index]
	}
	overflow := totalWidth > width
	height := float32(terminalHeaderHeight)
	if overflow {
		height += (ui.ScrollbarStyle{}).Resolve(c.Theme()).TrackWidth
	}
	var focused terminalTabFocus
	ui.ScrollHorizontal(c.Key("terminal-tabs")).Width(width).Height(height).Shrink(0).AlignItems(ui.Start).
		KeepScrollbars(true).Scrollbars(overflow).TrackScroll(&dock.tabScroll).Children(func() {
		ui.Row(c.Key("terminal-tab-strip")).Width(totalWidth).Height(terminalHeaderHeight).
			Shrink(0).Gap(terminalControlGap).AlignItems(ui.Center).Children(func() {
			for index, session := range dock.sessions {
				row, title, closeButton := d.terminalTab(c.Key(session.id), session, tabWidths[index], terminalToolSize, false)
				if dock.focusTab == session.id {
					title.Focus()
					dock.focusTab = 0
				}
				reveal := dock.tabToReveal == session.id
				if reveal {
					dock.tabToReveal = 0
				}
				if title.Focused() {
					focused = terminalTabFocus{session: session.id}
					reveal = reveal || (focused != dock.wideFocus && title.FocusVisible())
				} else if closeButton.Focused() {
					focused = terminalTabFocus{session: session.id, close: true}
					reveal = reveal || (focused != dock.wideFocus && closeButton.FocusVisible())
				}
				if reveal {
					row.ScrollIntoView()
				}
			}
		})
	})
	dock.wideFocus = focused
}

func (d *Desktop) terminalTab(c *ui.Context, session *terminalSession, width, height float32, listTrigger bool) (row, title, closeButton ui.Element) {
	dock := &d.terminal
	name := terminalTabTitle(c, session.id)
	tip := name
	if session.dir != "" {
		tip += "\n" + session.dir
	}
	colors := paletteColors(c)
	row = ui.Row(c).Width(width).Height(height).MinWidth(0).Shrink(0).AlignItems(ui.Center).
		Radius(4).Background(colors.surface)
	selected := dock.active == session
	if selected {
		row.Background(colors.selected)
	}
	row.Children(func() {
		title = shellRowBase(c.Key("select"), name, selected).Height(height).Radius(4).
			Padding(0, terminalTabLabelPadding).MinWidth(0).Grow(1).Shrink(1).Clip().Tooltip(tip).Children(func() {
				ui.Text(c, name).SingleLine().MinWidth(0).Shrink(1).TextColor(c.Theme().Text)
			if listTrigger {
				d.applicationIcon(c, "down", 14).Shrink(0)
			}
		})
		if listTrigger {
			title.Label(appLabel(c, "terminal.sessions")).Bind(&dock.sessionListTrigger).OnClick(func() {
				dock.sessionListOpen = !dock.sessionListOpen
				dock.focusSessionList = true
				dock.focusInput = false
			})
		} else {
			title.OnClick(func() { d.selectTerminal(session) })
		}
		closeLabel := fmt.Sprintf(appLabel(c, "terminal.close"), name)
		closeButton = d.terminalToolButton(c, "close", closeLabel, "close", nil, false, d.closing).
			Size(terminalTabCloseWidth, height).OnClick(func() { d.closeTerminal(session) })
	})
	return row, title, closeButton
}

func (d *Desktop) terminalSessionList(c *ui.Context, anchor ui.Element, listWidth, height float32) {
	dock := &d.terminal
	if dock.focusSessionList {
		dock.sessionListTrigger.Focus(c)
		dock.focusSessionList = false
	}
	contentHeight := float32(len(dock.sessions)*terminalSessionRowHeight + (len(dock.sessions)-1)*terminalControlGap)
	listHeight := min(contentHeight, max(terminalSessionRowHeight, height-terminalHeaderHeight-8))
	rowWidth := listWidth
	if listHeight < contentHeight {
		rowWidth -= (ui.ScrollbarStyle{}).Resolve(c.Theme()).TrackWidth
	}
	panel := ui.Popover(c, anchor, &dock.sessionListOpen, func() {
		ui.Scroll(c.Key("terminal-session-list")).Width(listWidth).Height(listHeight).Gap(terminalControlGap).
			KeepScrollbars(true).Children(func() {
			for _, session := range dock.sessions {
				d.terminalTab(c.Key("session-list-"+strconv.FormatUint(session.id, 10)), session, rowWidth, terminalSessionRowHeight, false)
			}
		})
	})
	if panel.Valid() && panel.Dismissed() && !panel.PressedOutside() {
		dock.sessionListTrigger.Focus(c)
	}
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
	}).Size(terminalToolSize, terminalToolSize).Padding(0).Shrink(0).Radius(4).
		Justify(ui.Center).Label(label).Tooltip(label).Disabled(disabled)
}
