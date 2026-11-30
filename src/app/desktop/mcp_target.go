package desktop

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/app/mcpcli"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
)

type mcpTarget struct {
	Session    *library.Session
	Connection *remote.Client
	Workspace  remote.Workspace
}

func (t mcpTarget) assigned() bool { return t.Session != nil || t.Connection != nil }

func (t mcpTarget) viewKey() string {
	if t.Session != nil {
		return t.Session.Scope()
	}
	if t.Connection == nil {
		return ""
	}
	identity := t.Connection.Identity()
	return identity.ServerID + "/" + identity.AccountID + "/" + identity.StartupID + "/" + t.Workspace.ID + "/" + t.Workspace.Generation
}

func (t mcpTarget) context(parent context.Context) context.Context {
	if t.Session != nil {
		return t.Session.Context
	}
	return parent
}

func (t mcpTarget) resolve(ctx context.Context, local *automation.Server) (mcpcli.Target, error) {
	if t.Connection != nil {
		return mcpcli.Target{Client: t.Connection, Workspace: t.Workspace}, nil
	}
	if local == nil {
		return mcpcli.Target{}, gitproject.ErrProviderClosed
	}
	connection, _, err := remote.ConnectLocal(ctx, local.Grant.Endpoint, local.Grant.Token, remote.Identity{StartupID: local.StartupID})
	if err != nil {
		return mcpcli.Target{}, err
	}
	result := mcpcli.Target{Client: connection, Release: connection.Close}
	if t.Session != nil {
		result.Workspace, err = connection.OpenWorkspace(ctx, t.Session.Workspace.ID)
		if err != nil {
			connection.Close()
			return mcpcli.Target{}, err
		}
	}
	return result, nil
}

func (s gitScope) connect(ctx context.Context, local *automation.Server) (gitproject.Client, func(), error) {
	target, err := s.resolve(ctx, local)
	if err != nil {
		return gitproject.Client{}, func() {}, err
	}
	release := target.Release
	if release == nil {
		release = func() {}
	}
	return gitproject.Client{Connection: target.Client, Workspace: target.Workspace, Generation: s.Generation}, release, nil
}

func startDesktopMCP(core *host.Runtime, desktop *Desktop) (*automation.Server, error) {
	id, account, token, err := host.MCPCredentials(core.StateDir, "")
	if err != nil {
		return nil, err
	}
	options := desktopAutomationOptions(core, desktop)
	options.DesktopUpdater = desktop
	options.Token, options.Administration = token, true
	options.WorkspaceTools = builtin.WorkspaceTools(core.Renderer, core.Documents)
	options.Remote = &automation.RemoteHost{
		ServerID: id, AccountID: account, StateDirectory: core.StateDir,
		OpenWorkspace: func(ctx context.Context, id string) (*library.Session, error) {
			return core.Session(ctx, id, nil)
		},
	}
	return automation.StartHost(core.Context, core.Files, core.Providers, true, options)
}

func desktopAutomationOptions(core *host.Runtime, d *Desktop) automation.Options {
	options := automation.Options{
		Settings: core.Store, DesktopSettings: core.DesktopSettings, Thumbnails: core.Thumbnails, Icons: core.Icons,
		IgnoreSettings: core.Ignores, SetGlobalIgnores: core.ReplaceGlobalIgnores,
	}
	if d == nil {
		return options
	}
	options.SettingsChanged = func() { d.publishSettingsChange(nil) }
	options.WorkspacePolicyChanged = func(session *library.Session) {
		d.publishSettingsChange(func() {
			if d.ignoreEditor.session == session {
				d.ignoreEditor.localChanged = true
			}
		})
	}
	options.SortChanged = func(library.SortSpec) {
		d.publishSettingsChange(func() {
			d.settings.Sort = d.store.Snapshot().Sort
			d.refreshPanes()
		})
	}
	options.ProvidersChanged = func() { d.publishSettingsChange(func() { d.providersChanged(nil) }) }
	options.WorkspaceChanged = func() {
		d.publishSettingsChange(func() { d.settings.Workspaces = d.store.Snapshot().Workspaces })
	}
	return options
}

func (d *Desktop) publishSettingsChange(apply func()) {
	mygo.RunOnMain(func() {
		if d.window != nil {
			d.window.Update(func() {
				if !d.closing && apply != nil {
					apply()
				}
			})
		}
	})
}
