package desktop

import (
	"context"
	"fmt"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/app/mcpcli"
	"github.com/lcgamedevelop/GAsset/src/app/runtimeassets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const terminalSessionLimit = 8

type terminalDock struct {
	visible    bool
	position   string
	belowShare float32
	rightShare float32
	next       uint64
	sessions   []*terminalSession
	active     *terminalSession
	input      ui.Handle
	focusInput bool
	work       sync.WaitGroup
}

type terminalSession struct {
	id     uint64
	cancel context.CancelFunc
	term   *terminal.Terminal
	dir    string
	err    error
	mcp    bool
}

func (d *Desktop) toggleTerminal() {
	if d.closing {
		return
	}
	d.terminal.visible = !d.terminal.visible
	d.terminal.focusInput = d.terminal.visible
	if d.terminal.visible && len(d.terminal.sessions) == 0 {
		d.startTerminal()
	}
}

func (d *Desktop) startTerminal() {
	d.openTerminal(false)
}

func (d *Desktop) startMCPTerminal() {
	d.openTerminal(true)
}

func (d *Desktop) openTerminal(mcp bool) {
	dock := &d.terminal
	if d.closing || len(dock.sessions) >= terminalSessionLimit {
		return
	}
	settings := d.pluginUI.settings.values.Terminal
	var root library.Root
	if !mcp && settings.Directory == "workspace" && d.remote.active == "" {
		if workspace, ok := d.workspace(); ok && len(workspace.Roots) != 0 {
			root = workspace.Roots[0]
		}
	}
	ctx, cancel := context.WithCancel(d.context)
	dock.next++
	session := &terminalSession{id: dock.next, cancel: cancel, mcp: mcp}
	dock.sessions = append(dock.sessions, session)
	dock.active, dock.focusInput = session, true
	dock.work.Go(func() {
		options := terminalLaunchOptions(settings)
		options.OnKey = d.terminalShortcut
		var console net.Conn
		if mcp {
			connection, input := net.Pipe()
			console, options.Conn = input, connection
			options.NoClipboardWrite = true
			context.AfterFunc(ctx, func() {
				_ = connection.Close()
				_ = input.Close()
			})
		}
		term, dir, err := newWorkspaceTerminal(ctx, options, root)
		if console != nil {
			if err != nil {
				_ = options.Conn.Close()
				_ = console.Close()
			} else {
				runner := &mcpcli.Runner{Resolve: d.resolveTerminalMCP}
				dock.work.Go(func() { runner.ServeTerminal(ctx, console) })
			}
		}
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
	if dock.active == session {
		dock.active, dock.focusInput = nil, false
		if len(dock.sessions) > 0 {
			dock.active = dock.sessions[min(index, len(dock.sessions)-1)]
			dock.focusInput = true
		}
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
