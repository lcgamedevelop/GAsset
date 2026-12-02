package desktop

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/app/runtimeassets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const terminalSessionLimit = 8

type terminalDock struct {
	visible            bool
	position           string
	belowShare         float32
	rightShare         float32
	next               uint64
	sessions           []*terminalSession
	active             *terminalSession
	input              ui.Handle
	focusInput         bool
	focusTab           uint64
	focusAdd           bool
	wideTabs           bool
	tabScroll          ui.ScrollState
	tabToReveal        uint64
	wideFocus          terminalTabFocus
	sessionListOpen    bool
	sessionListTrigger ui.Handle
	focusSessionList   bool
	work               sync.WaitGroup
}

type terminalTabFocus struct {
	session uint64
	close   bool
}

type terminalSession struct {
	id     uint64
	cancel context.CancelFunc
	term   *terminal.Terminal
	dir    string
	err    error
}

func (d *Desktop) toggleTerminal() {
	if d.closing {
		return
	}
	dock := &d.terminal
	dock.visible = !dock.visible
	dock.focusInput = dock.visible
	dock.sessionListOpen, dock.focusSessionList = false, false
	dock.focusTab, dock.focusAdd = 0, false
	if dock.visible && len(dock.sessions) == 0 {
		d.startTerminal()
	}
}

func (d *Desktop) startTerminal() {
	dock := &d.terminal
	if d.closing || len(dock.sessions) >= terminalSessionLimit {
		return
	}
	settings := d.pluginUI.settings.values.Terminal
	var root library.Root
	if settings.Directory == "workspace" && d.remote.active == "" {
		if workspace, ok := d.workspace(); ok && len(workspace.Roots) != 0 {
			root = workspace.Roots[0]
		}
	}
	ctx, cancel := context.WithCancel(d.context)
	dock.next++
	session := &terminalSession{id: dock.next, cancel: cancel}
	dock.sessions = append(dock.sessions, session)
	d.selectTerminal(session)
	dock.work.Go(func() {
		options := terminalLaunchOptions(settings)
		options.OnKey = d.terminalShortcut
		term, dir, err := newWorkspaceTerminal(ctx, options, root)
		if ctx.Err() == nil {
			// Shutdown drains these workers before quitting the main loop.
			taken := make(chan bool, 1)
			d.window.Update(func() {
				if ctx.Err() != nil {
					taken <- false
					return
				}
				session.term, session.dir, session.err = term, dir, err
				if term != nil {
					applyTerminalAppearance(term, settings, d.pluginUI.settings.values.Terminal)
				}
				taken <- true
			})
			if <-taken {
				return
			}
		}
		stopTerminal(term)
	})
}

func (d *Desktop) selectTerminal(session *terminalSession) {
	dock := &d.terminal
	dock.active, dock.focusInput = session, true
	dock.sessionListOpen, dock.focusSessionList = false, false
	dock.focusTab, dock.focusAdd = 0, false
	dock.tabToReveal = session.id
	if session.term == nil {
		dock.focusTab = session.id
	}
}

func newWorkspaceTerminal(ctx context.Context, options terminal.Options, root library.Root) (*terminal.Terminal, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if root.Path != "" {
		path, err := root.Resolve("")
		if err != nil {
			return nil, "", fmt.Errorf("resolve terminal startup directory: %w", err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, "", fmt.Errorf("read terminal startup directory: %w", err)
		}
		if !info.IsDir() {
			return nil, "", fmt.Errorf("terminal startup directory is not a directory: %s", path)
		}
		options.Dir = path
	}
	if err := runtimeassets.PrepareTerminal(); err != nil {
		return nil, options.Dir, err
	}
	if err := ctx.Err(); err != nil {
		return nil, options.Dir, err
	}
	term, err := terminal.New(options)
	return term, options.Dir, err
}

func (d *Desktop) closeTerminal(session *terminalSession) {
	dock := &d.terminal
	index := slices.Index(dock.sessions, session)
	if index < 0 {
		return
	}
	dock.sessions = slices.Delete(dock.sessions, index, index+1)
	dock.sessionListOpen, dock.focusSessionList = false, false
	dock.focusInput, dock.focusAdd, dock.focusTab = false, false, 0
	if dock.active == session {
		if len(dock.sessions) == 0 {
			dock.active = nil
			dock.focusAdd, dock.tabToReveal = true, 0
		} else {
			d.selectTerminal(dock.sessions[min(index, len(dock.sessions)-1)])
		}
	} else if dock.active != nil && dock.active.term != nil {
		dock.focusInput = true
	} else if dock.active != nil && !dock.wideTabs {
		dock.focusTab = dock.active.id
	} else {
		dock.focusAdd = true
	}
	dock.stop(session)
}

func (dock *terminalDock) stop(session *terminalSession) {
	session.cancel()
	if term := session.term; term != nil {
		dock.work.Go(func() { stopTerminal(term) })
	}
}

func (dock *terminalDock) stopAll() {
	for _, session := range dock.sessions {
		dock.stop(session)
	}
	dock.sessions, dock.active = nil, nil
	dock.visible, dock.focusInput = false, false
	dock.sessionListOpen, dock.focusSessionList = false, false
	dock.focusTab, dock.focusAdd, dock.tabToReveal = 0, false, 0
}

func stopTerminal(term *terminal.Terminal) {
	if term == nil {
		return
	}
	_ = term.Close()
	select {
	case <-term.Done():
	case <-time.After(3 * time.Second):
		// MyGo gives a running shell two seconds to exit before killing it.
	}
}

func (d *Desktop) workspaceShortcut(c *ui.Context, mods ui.Modifiers, key ui.Key, handler func()) {
	if !d.terminalFocused(c) {
		c.OnWindowShortcut(mods, key, handler)
	}
}

func (d *Desktop) terminalFocused(c *ui.Context) bool {
	return d.terminal.visible && d.terminal.input.Focused(c)
}
