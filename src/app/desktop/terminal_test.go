package desktop

import (
	"context"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/app/runtimeassets"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestTerminalWorkspaceSplitAndInput(t *testing.T) {
	if err := runtimeassets.PrepareTerminal(); err != nil {
		t.Fatal(err)
	}
	d := &Desktop{
		context: t.Context(), sidebarWidth: 180, sidebarShare: 42,
		pluginUI: pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
	}
	t.Cleanup(func() {
		d.terminal.stopAll()
		d.terminal.work.Wait()
	})
	inputs := []chan string{make(chan string, 8), make(chan string, 8)}
	for i, input := range inputs {
		reader, writer := io.Pipe()
		t.Cleanup(func() { _ = writer.Close() })
		term, err := terminal.New(terminal.Options{
			Conn: terminalTestSource{PipeReader: reader, input: input}, NoBlink: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		term.Feed([]byte("session output"))
		session := &terminalSession{id: uint64(i + 1), term: term, cancel: func() {}}
		d.terminal.sessions = append(d.terminal.sessions, session)
	}
	d.terminal.active = d.terminal.sessions[0]
	tester := ui.NewTester(d.view, 800, 560)
	tester.SetLocale("en")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	find := func(label string) ui.Rect {
		t.Helper()
		bounds, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		return bounds
	}
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	checkSidebarToggle := func() {
		t.Helper()
		active, before := d.terminal.active, find("Terminal Input")
		click("Collapse Sidebar")
		if d.terminal.active != active || find("Terminal Input").W <= before.W {
			t.Fatal("collapsing the sidebar did not keep the terminal session and grow its layout")
		}
		click("Expand Sidebar")
		if d.terminal.active != active || find("Terminal Input") != before {
			t.Fatal("expanding the sidebar did not restore the terminal layout and session")
		}
	}
	tester.Frame()
	page, sidebar := find("No workspaces yet"), find("Plugins")
	click("Show Terminal")
	below := find("Terminal Input")
	if below.Y <= find("No workspaces yet").Y || find("Plugins") != sidebar {
		t.Fatalf("terminal did not open below the existing page: %+v", below)
	}
	checkSidebarToggle()
	y, x := below.Y-32, below.X+below.W/2
	tester.Press(x, y)
	tester.Move(x, y-45)
	tester.Release(x, y-45)
	tester.Frame()
	resizedBelow := find("Terminal Input")
	if resizedBelow.Y >= below.Y-15 {
		t.Fatalf("bottom divider did not resize: before %+v, after %+v", below, resizedBelow)
	}
	click("Terminal 2")
	active := d.terminal.active

	click("Place Terminal on Right")
	right := find("Terminal Input")
	if right.X <= find("No workspaces yet").X || right.Y != 32 {
		t.Fatalf("terminal did not move to the right: %+v", right)
	}
	checkSidebarToggle()
	x, y = right.X-1, right.Y+right.H/2
	tester.Press(x, y)
	tester.Move(x-36, y)
	tester.Release(x-36, y)
	tester.Frame()
	resizedRight := find("Terminal Input")
	if resizedRight.X >= right.X-12 {
		t.Fatalf("side divider did not resize: before %+v, after %+v", right, resizedRight)
	}
	find("New Terminal Session")

	d.sidebarWidth = 650
	tester.Frame()
	narrow := find("Terminal Input")
	place := find("Place Terminal Below")
	if place.X < narrow.X || place.X+place.W > narrow.X+narrow.W || place.Y+place.H > narrow.Y {
		t.Fatalf("placement control clipped in the narrow terminal: button %+v, input %+v", place, narrow)
	}
	d.sidebarWidth = 180
	tester.Frame()

	hide := find("Hide Terminal")
	tester.ClickAt(hide.X+hide.W/2, hide.Y+hide.H/2)
	tester.Frame()
	if d.terminal.visible || find("No workspaces yet") != page || find("Plugins") != sidebar {
		t.Fatal("hiding the terminal changed the original workspace geometry")
	}
	click("Show Terminal")
	if d.terminal.active != active || find("Terminal Input") != resizedRight || !strings.Contains(active.term.Text(), "session output") {
		t.Fatal("reopening lost the active session or split size")
	}

	d.preview = previewState{full: true, renderer: "uipreview", entry: library.Entry{Name: "main.uipreview"},
		bridge: &documents.Bridge{}, returnTo: returnToFiles}
	tester.Frame()
	find("Back to Files")
	terminalBounds := find("Terminal Input")
	tester.ClickAt(terminalBounds.X+12, terminalBounds.Y+18)
	tester.Key(0, ui.KeyEscape)
	if !d.preview.full {
		t.Fatal("Escape in the terminal closed the workspace document")
	}
	select {
	case got := <-inputs[1]:
		if got != "\x1b" {
			t.Fatalf("terminal received %q, expected Escape", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Escape did not reach the terminal")
	}

	click("Place Terminal Below")
	if find("Terminal Input") != resizedBelow || d.terminal.active != active {
		t.Fatal("moving the terminal lost the independent bottom size or active session")
	}
	click("Close Terminal Session")
	if len(d.terminal.sessions) != 1 || d.terminal.active != d.terminal.sessions[0] {
		t.Fatal("closing a terminal did not select the remaining session")
	}
}

type terminalTestSource struct {
	*io.PipeReader
	input chan<- string
}

func (source terminalTestSource) Write(value []byte) (int, error) {
	select {
	case source.input <- string(value):
	default:
	}
	return len(value), nil
}

func TestTerminalLaunchUsesLocalMountedDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settings := preferences.DefaultDesktop().Terminal
	settings.Scrollback, settings.Blink, settings.FontSize = 0, false, 18
	options := terminalLaunchOptions(settings)
	if options.Scrollback != -1 || !options.NoBlink || options.Font.Size != 18 {
		t.Fatalf("unexpected terminal launch options: %+v", options)
	}
	if runtime.GOOS == "windows" {
		options.Command = []string{"cmd.exe", "/d", "/q", "/c", "echo GASSET_TERMINAL_OK && cd"}
	} else {
		options.Command = []string{"sh", "-c", "printf 'GASSET_TERMINAL_OK\\n'; pwd"}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	term, startedIn, err := newWorkspaceTerminal(ctx, options, library.Root{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer stopTerminal(term)
	select {
	case <-term.Done():
	case <-ctx.Done():
		t.Fatalf("shell did not exit: %v", ctx.Err())
	}
	text := strings.ReplaceAll(term.Text(), "\n", "")
	if startedIn != dir || term.ExitCode() != 0 || !strings.Contains(text, "GASSET_TERMINAL_OK") ||
		!strings.Contains(strings.ToLower(text), strings.ToLower(dir)) {
		t.Fatalf("shell result: directory %q, exit %d, text %q", startedIn, term.ExitCode(), text)
	}
}
