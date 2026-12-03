package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

type Runtime struct {
	Context         context.Context
	Store           *library.Workspaces
	Ignores         *library.GlobalIgnoreStore
	Providers       *plugins.Host
	Files           *library.Files
	StateDir        string
	Renderer        *rendering.Renderer
	Documents       documents.Compilers
	History         *documents.HistorySettings
	Thumbnails      *thumbnails.Service
	Icons           *preferences.IconStore
	DesktopSettings *preferences.DesktopStore
	Installation    *Installation
	Tasks           *tasks.Registry
	cancel          context.CancelFunc
	mu              sync.Mutex
	sessions        map[string]*library.Session
	closeOnce       sync.Once
	closeErr        error
	ownership       *os.File
}

func Open(parent context.Context, stateDir, executable string, compilers documents.Compilers, safeMode ...bool) (*Runtime, error) {
	startup := Startup{SafeMode: len(safeMode) != 0 && safeMode[0]}
	if filepath.IsAbs(executable) {
		installation, err := IdentifyInstallation(executable)
		if err != nil {
			return nil, fmt.Errorf("identify the GAsset installation before opening the host: %w", err)
		}
		startup.Installation = installation
	}
	return OpenPrepared(parent, stateDir, compilers, startup)
}

type Startup struct {
	Installation *Installation
	Packages     *bundles.Source
	SafeMode     bool
}

func OpenPrepared(parent context.Context, stateDir string, compilers documents.Compilers, startup Startup) (*Runtime, error) {
	var ownership *os.File
	var store *library.Workspaces
	openState := func() error {
		var err error
		ownership, err = AcquireOwnership(stateDir)
		if err == nil {
			store, err = library.OpenWorkspaces(stateDir)
			if err != nil {
				_ = ownership.Close()
			}
		}
		return err
	}
	var err error
	if startup.Installation != nil {
		err = startup.Installation.WithCurrentRead(openState)
	} else {
		err = openState()
	}
	if err != nil {
		return nil, err
	}
	files := library.NewFiles(stateDir)
	ignores, err := library.OpenGlobalIgnoreStore(stateDir)
	if err != nil {
		_ = ownership.Close()
		return nil, err
	}
	live := tasks.New()
	ctx, cancel := context.WithCancel(tasks.WithRegistry(parent, live))
	var sources []bundles.Source
	if startup.Packages != nil {
		sources = append(sources, *startup.Packages)
	}
	providers, err := plugins.OpenHost(ctx, stateDir, startup.SafeMode, sources...)
	if err != nil {
		cancel()
		_ = ownership.Close()
		return nil, err
	}
	renderer := rendering.New(ctx)
	return &Runtime{
		Context: ctx, Store: store, Ignores: ignores, Providers: providers, Files: files,
		StateDir: stateDir, cancel: cancel, sessions: make(map[string]*library.Session),
		Renderer: renderer, Documents: compilers, Thumbnails: thumbnails.New(ctx, stateDir, providers, renderer, compilers),
		History:         documents.OpenHistorySettings(stateDir),
		Icons:           preferences.OpenIcons(stateDir),
		DesktopSettings: preferences.OpenDesktop(stateDir),
		Installation:    startup.Installation,
		Tasks:           live,
		ownership:       ownership,
	}, nil
}

func (r *Runtime) Session(ctx context.Context, id string, changed func(library.ScanStatus)) (*library.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.Context.Err(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if current := r.sessions[id]; current != nil && current.Context.Err() == nil {
		return current, nil
	}
	workspace, ok := r.Store.Lookup(id)
	if !ok {
		return nil, errors.New("workspace is no longer registered")
	}
	session, err := library.OpenSessionWithIgnores(r.Context, r.StateDir, workspace, r.Providers.WorkspaceClassifier(workspace), changed, r.Ignores.Snapshot)
	if err == nil {
		r.sessions[id] = session
		r.Thumbnails.Track(session)
		r.Providers.Unity().Track(session)
		r.Providers.ObserveCatalog(session)
	}
	return session, err
}

func (r *Runtime) ReplaceGlobalIgnores(ctx context.Context, rules library.GlobalIgnores) error {
	if err := r.Ignores.Replace(ctx, rules); err != nil {
		return err
	}
	go func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, session := range r.sessions {
			session.Refresh()
		}
	}()
	return nil
}

func (r *Runtime) StopAdmission() {
	r.cancel()
}

func (r *Runtime) OpenWorkspaceCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions)
}

// CloseWorkspace drains and retires the current generation. The next open
// creates a new generation while keeping the workspace registration.
func (r *Runtime) CloseWorkspace(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	session := r.sessions[id]
	if session == nil {
		return nil
	}
	session.StopAdmission()
	r.Providers.CloseScope(session.Scope())
	err := session.Close()
	delete(r.sessions, id)
	return err
}

func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		r.mu.Lock()
		sessions := r.sessions
		r.sessions = make(map[string]*library.Session)
		r.mu.Unlock()
		r.Thumbnails.Close()
		for _, session := range sessions {
			r.Providers.CloseScope(session.Scope())
			r.closeErr = errors.Join(r.closeErr, session.Close())
		}
		r.Providers.CloseScope("")
		r.Renderer.Close()
		r.closeErr = errors.Join(r.closeErr, r.ownership.Close())
	})
	return r.closeErr
}
