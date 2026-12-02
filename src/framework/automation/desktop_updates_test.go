package automation

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type updateFixture struct {
	started chan string
}

func (f updateFixture) UpdateStatus(context.Context) (DesktopUpdateStatus, error) {
	return DesktopUpdateStatus{Enabled: true, CurrentVersion: "0.0.1", Phase: "idle"}, nil
}

func (f updateFixture) CheckForUpdates(context.Context) (DesktopUpdateStatus, error) {
	return DesktopUpdateStatus{Enabled: true, CurrentVersion: "0.0.1", AvailableVersion: "0.0.2", Phase: "available"}, nil
}

func (f updateFixture) PrepareUpdateInstall(_ context.Context, version string) (DesktopUpdateStatus, func(), error) {
	if version != "0.0.2" {
		return DesktopUpdateStatus{}, nil, errors.New("version is unavailable")
	}
	return DesktopUpdateStatus{Enabled: true, CurrentVersion: "0.0.1", AvailableVersion: version, Phase: "installing"},
		func() { f.started <- version }, nil
}

func TestDesktopUpdateToolsRequireTheLocalApplicationScope(t *testing.T) {
	core, err := host.Open(t.Context(), t.TempDir(), "unused", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	workspace, err := core.Store.Add("Assets", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	updates := updateFixture{started: make(chan string, 1)}
	const statusTool = "gasset.framework.application.update_status"
	const checkTool = "gasset.framework.application.check_for_updates"
	const installTool = "gasset.framework.application.install_update"
	for _, mode := range []struct {
		name  string
		admin bool
		tools DesktopUpdater
	}{
		{"headless", true, nil},
		{"read-only", false, updates},
		{"desktop", true, updates},
	} {
		t.Run(mode.name, func(t *testing.T) {
			server, err := StartHost(core.Context, core.Files, core.Providers, true, Options{
				Settings: core.Store, Administration: mode.admin, DesktopUpdater: mode.tools,
				Remote: &RemoteHost{
					ServerID: "update-fixture", AccountID: "local", StateDirectory: core.StateDir,
					OpenWorkspace: func(ctx context.Context, id string) (*library.Session, error) {
						return core.Session(ctx, id, nil)
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			client, _, err := remote.ConnectLocal(ctx, server.Grant.Endpoint, server.Grant.Token, remote.Identity{})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			assertTools := func(scope remote.Workspace, present bool) {
				t.Helper()
				tools, err := client.Tools(ctx, scope)
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{statusTool, checkTool, installTool} {
					if found := slices.ContainsFunc(tools, func(tool *mcp.Tool) bool { return tool.Name == name }); found != present {
						t.Fatalf("discovery of %s in %q = %v", name, scope.ID, found)
					}
				}
			}
			assertTools(remote.Workspace{}, mode.admin && mode.tools != nil)
			if mode.tools == nil || !mode.admin {
				return
			}
			grant, err := client.OpenWorkspace(ctx, workspace.ID)
			if err != nil {
				t.Fatal(err)
			}
			assertTools(grant, false)

			var status DesktopUpdateStatus
			if err := client.CallTool(ctx, statusTool, remote.Workspace{}, struct{}{}, &status); err != nil ||
				!status.Enabled || status.CurrentVersion != "0.0.1" {
				t.Fatalf("unexpected update status %+v: %v", status, err)
			}
			if err := client.CallTool(ctx, checkTool, remote.Workspace{}, struct{}{}, &status); err != nil ||
				status.AvailableVersion != "0.0.2" {
				t.Fatalf("unexpected check result %+v: %v", status, err)
			}
			if err := client.CallTool(ctx, installTool, remote.Workspace{}, map[string]string{"version": "0.0.3"}, &status); err == nil {
				t.Fatal("install accepted a different version")
			}
			if err := client.CallTool(ctx, installTool, remote.Workspace{}, map[string]string{"version": "0.0.2"}, &status); err != nil ||
				status.Phase != "installing" {
				t.Fatalf("install was not acknowledged: %+v, %v", status, err)
			}
			select {
			case version := <-updates.started:
				if version != "0.0.2" {
					t.Fatalf("started version %q", version)
				}
			case <-ctx.Done():
				t.Fatal("the acknowledged install did not start")
			}
		})
	}
}
