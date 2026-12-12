package headless

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin"
)

type Options struct {
	StateDir       string
	Mounts         []string
	Workspace      string
	Listen         string
	TokenFile      string
	ReadyFile      string
	Writes         bool
	Certificate    string
	Key            string
	Administration bool
	AllowHTTP      bool
	SFTPConfig     string
	SafeMode       bool
	Startup        *host.Startup
}

type Readiness struct {
	Endpoint          string                 `json:"url"`
	ServerID          string                 `json:"server_id"`
	StartupID         string                 `json:"startup_id"`
	WorkspaceID       string                 `json:"workspace_id,omitempty"`
	WorkspaceEndpoint string                 `json:"workspace_url,omitempty"`
	PluginStartup     *plugins.StartupReport `json:"plugin_startup,omitempty"`
}

func Run(ctx context.Context, options Options, compilers documents.Compilers) (err error) {
	var core *host.Runtime
	if options.Startup != nil {
		core, err = host.OpenPrepared(ctx, options.StateDir, compilers, *options.Startup)
	} else {
		var executable string
		executable, err = os.Executable()
		if err == nil {
			core, err = host.Open(ctx, options.StateDir, executable, compilers, options.SafeMode)
		}
	}
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, core.Close())
	}()
	settings := core.Store.Snapshot()
	if len(settings.Workspaces) == 0 && len(options.Mounts) > 0 {
		name := options.Workspace
		if name == "" {
			name = "Workspace"
		}
		if _, err := core.Store.Add(name, options.Mounts); err != nil {
			return err
		}
		settings = core.Store.Snapshot()
	}
	id := settings.Active
	if options.Workspace != "" {
		id = ""
		for _, workspace := range settings.Workspaces {
			if workspace.ID == options.Workspace {
				id = workspace.ID
				break
			}
		}
		if id == "" {
			for _, workspace := range settings.Workspaces {
				if workspace.Name == options.Workspace {
					if id != "" {
						return errors.New("workspace name is ambiguous; use its registered ID")
					}
					id = workspace.ID
				}
			}
		}
		if id == "" {
			return errors.New("requested workspace is not registered")
		}
	}
	if id != "" {
		if _, err := core.Session(core.Context, id, nil); err != nil {
			return err
		}
	}
	var workspaceLimit string
	if options.Workspace != "" {
		workspaceLimit = id
	}
	serverID, accountID, token, err := host.MCPCredentials(options.StateDir, options.TokenFile)
	if err != nil {
		return err
	}
	sftp, err := automation.OpenSFTPHost(core.Context, options.SFTPConfig)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, sftp.Close()) }()
	stopped, stop := context.WithCancel(ctx)
	defer stop()
	server, err := automation.StartHost(core.Context, core.Files, core.Providers, options.Writes, automation.Options{
		WorkspaceTools: builtin.WorkspaceTools(core.Renderer, core.Documents),
		Listen:         options.Listen, Token: token, Certificate: options.Certificate, Key: options.Key,
		AllowHTTP: options.AllowHTTP,
		Settings:  core.Store, OnStop: stop,
		Thumbnails:       core.Thumbnails,
		Icons:            core.Icons,
		DesktopSettings:  core.DesktopSettings,
		Administration:   options.Administration,
		IgnoreSettings:   core.Ignores,
		SetGlobalIgnores: core.ReplaceGlobalIgnores,
		Remote: &automation.RemoteHost{
			ServerID: serverID, AccountID: accountID, StateDirectory: options.StateDir, WorkspaceLimit: workspaceLimit, SFTP: sftp,
			OpenWorkspace: func(ctx context.Context, id string) (*library.Session, error) {
				return core.Session(ctx, id, nil)
			},
			CloseWorkspace: core.CloseWorkspace,
			Status: func() automation.HostStatus {
				return automation.HostStatus{StateDirectory: options.StateDir, StartupScan: id != "",
					OpenedWorkspaces: core.OpenWorkspaceCount(), BackgroundPlugins: []string{}}
			},
		},
	})
	if err != nil {
		return err
	}
	defer func() {
		core.StopAdmission()
		err = errors.Join(err, server.Close())
	}()
	notice := Readiness{Endpoint: server.Grant.Endpoint, ServerID: serverID, StartupID: server.StartupID, WorkspaceID: id}
	if startup := core.Providers.StartupReport(); startup.HasNotice() {
		notice.PluginStartup = &startup
	}
	if id != "" {
		notice.WorkspaceEndpoint = server.WorkspaceEndpoint(id)
	}
	ready, _ := json.Marshal(notice)
	if options.ReadyFile != "" {
		err = library.ReplaceFile(options.ReadyFile, func(file *os.File) error {
			_, err := file.Write(ready)
			return err
		})
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stdout, string(ready))
	<-stopped.Done()
	return nil
}
