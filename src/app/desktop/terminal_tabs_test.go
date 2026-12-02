package desktop

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func terminalTabsFixture(t *testing.T, position string, width, height int) (*Desktop, *ui.Tester, map[uint64]bool) {
	t.Helper()
	d := &Desktop{
		context: t.Context(), sidebarWidth: 180, sidebarShare: 42,
		pluginUI: pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
	}
	canceled := make(map[uint64]bool)
	for id := uint64(1); id <= terminalSessionLimit; id++ {
		d.terminal.sessions = append(d.terminal.sessions, &terminalSession{id: id, cancel: func() {
			canceled[id] = true
		}})
	}
	d.terminal.visible = true
	d.terminal.position = position
	d.terminal.active = d.terminal.sessions[0]
	tester := ui.NewTester(d.view, width, height)
	tester.SetLocale("en")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Frame()
	return d, tester, canceled
}

func terminalControlBounds(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	frame, exists := tester.Find(label)
	if !exists {
		t.Fatalf("missing %s", label)
	}
	return frame
}

func clickTerminalControl(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
}

func TestTerminalWideTabsScrollAndClose(t *testing.T) {
	d, tester, canceled := terminalTabsFixture(t, preferences.TerminalBelow, 960, 540)
	dock := &d.terminal
	first, last := dock.sessions[0], dock.sessions[7]
	place := terminalControlBounds(t, tester, "Place Terminal on Right")
	hide := terminalControlBounds(t, tester, "Hide Terminal")
	tab := terminalControlBounds(t, tester, "Terminal 1")
	x, y := tab.X+tab.W/2, tab.Y+tab.H/2
	if !dock.wideTabs || dock.tabScroll.MaxX <= 0 || tester.HasText("MCP") {
		t.Fatal("expected an overflowing shell-only wide tab strip")
	}

	d.selectTerminal(last)
	tester.Frame()
	if dock.tabScroll.X != dock.tabScroll.MaxX {
		t.Fatalf("the newly active last tab was not revealed, offset %g", dock.tabScroll.X)
	}
	tester.Scroll(x, y, -2000, 0)
	tester.Frame()
	if dock.tabScroll.X != 0 || dock.active != last {
		t.Fatal("manual scrolling did not move away from the selected tab")
	}

	clickTerminalControl(t, tester, "Terminal 1")
	for step := 0; step < 15; step++ {
		tester.Key(0, ui.KeyTab)
		tester.Frame()
	}
	if dock.tabScroll.X == 0 || !tester.Focused("Close Terminal 8") {
		t.Fatal("keyboard navigation did not expose the last close action")
	}
	tester.Scroll(x, y, -2000, 0)
	tester.Frame()
	barY := tab.Y + tab.H + 8
	tester.Press(x, barY)
	tester.Move(place.X-5, barY)
	tester.Release(place.X-5, barY)
	tester.Frame()
	if dock.tabScroll.X != dock.tabScroll.MaxX {
		t.Fatal("dragging the horizontal scrollbar did not reach the last tab")
	}
	before := dock.tabScroll.X
	clickTerminalControl(t, tester, "Close Terminal 8")
	if !canceled[8] || len(canceled) != 1 || dock.active != first ||
		math.Abs(float64(dock.tabScroll.X-min(before, dock.tabScroll.MaxX))) > 1 ||
		!tester.Focused("New Terminal Session") {
		t.Fatalf("inactive close changed the target, selection, or viewport, canceled %v, offset %g", canceled, dock.tabScroll.X)
	}
	if !dock.wideTabs || terminalControlBounds(t, tester, "Place Terminal on Right") != place ||
		terminalControlBounds(t, tester, "Hide Terminal") != hide {
		t.Fatal("the panel actions moved with the tabs")
	}
	tester.SetSize(1600, 540)
	tester.Frame()
	if !dock.wideTabs || dock.tabScroll.MaxX != 0 {
		t.Fatal("the wide layout did not show the full strip when space was available")
	}
}

func TestTerminalCompactTabsCloseAndResize(t *testing.T) {
	d, tester, canceled := terminalTabsFixture(t, preferences.TerminalRight, 720, 225)
	dock := &d.terminal
	first := dock.active
	if dock.wideTabs {
		t.Fatal("expected the compact tab layout")
	}
	clickTerminalControl(t, tester, "Terminal Sessions")
	listRow := terminalControlBounds(t, tester, "Close Terminal 2")
	tester.Scroll(listRow.X+listRow.W/2, listRow.Y+listRow.H/2, 0, 2000)
	tester.Frame()
	clickTerminalControl(t, tester, "Close Terminal 8")
	if dock.sessionListOpen || !canceled[8] || len(canceled) != 1 || dock.active != first {
		t.Fatal("the compact list did not close the requested inactive shell")
	}

	clickTerminalControl(t, tester, "Terminal Sessions")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if dock.sessionListOpen || !tester.Focused("Terminal Sessions") {
		t.Fatal("Escape did not dismiss the list and restore its focus")
	}
	clickTerminalControl(t, tester, "Terminal Sessions")
	if !d.terminalShortcut(0, ui.KeyEscape) {
		t.Fatal("the terminal callback forwarded Escape while the list was open")
	}
	tester.Frame()
	if dock.sessionListOpen || !tester.Focused("Terminal Sessions") {
		t.Fatal("Escape in terminal input did not restore the list trigger")
	}
	clickTerminalControl(t, tester, "Terminal Sessions")
	dock.position = preferences.TerminalBelow
	tester.Frame()
	if !dock.wideTabs || dock.sessionListOpen || dock.active != first {
		t.Fatal("the layout switch did not retire the list and preserve the session")
	}
	for _, session := range append([]*terminalSession(nil), dock.sessions[1:]...) {
		d.closeTerminal(session)
	}
	dock.position = preferences.TerminalRight
	d.sidebarWidth = 600
	tester.Frame()
	clickTerminalControl(t, tester, "Close Terminal 1")
	if !dock.visible || dock.active != nil || len(dock.sessions) != 0 ||
		!tester.HasText("Open a new terminal session with +.") ||
		!tester.Focused("New Terminal Session") {
		t.Fatal("closing the last narrow tab did not leave a focused empty dock")
	}
}
