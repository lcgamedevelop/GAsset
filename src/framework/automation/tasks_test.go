package automation

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func TestScopedMCPFileTaskCanBeStoppedWhileQueued(t *testing.T) {
	runtime, err := host.Open(t.Context(), t.TempDir(), "unused", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	root := t.TempDir()
	workspace, err := runtime.Store.Add("Assets", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	server, err := StartHost(runtime.Context, runtime.Files, runtime.Providers, true, Options{
		Settings: runtime.Store, Remote: &RemoteHost{
			ServerID: "task-fixture", AccountID: "scoped-caller", StateDirectory: runtime.StateDir, WorkspaceLimit: workspace.ID,
			OpenWorkspace: func(ctx context.Context, id string) (*library.Session, error) {
				return runtime.Session(ctx, id, nil)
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
	granted, err := client.OpenWorkspace(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	locked, unlock := make(chan struct{}), make(chan struct{})
	var unlockOnce sync.Once
	release := func() { unlockOnce.Do(func() { close(unlock) }) }
	defer release()
	go func() {
		_ = runtime.Files.WithSourceWrite(ctx, func() error {
			close(locked)
			<-unlock
			return nil
		})
	}()
	select {
	case <-locked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	const name = "Queued folder"
	outcome := make(chan error, 1)
	go func() {
		var receipt library.Receipt
		outcome <- client.CallTool(ctx, "file_action", granted, ActionRequest{
			Action: library.NewFolder, Name: name, DestinationRoot: workspace.Roots[0].ID,
		}, &receipt)
	}()
	var visible TaskListResult
	for len(visible.Tasks) == 0 {
		if err := client.CallTool(ctx, TaskListTool, remote.Workspace{}, struct{}{}, &visible); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-outcome:
			t.Fatalf("file operation finished before entering the queue: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	row := visible.Tasks[0]
	if len(visible.Tasks) != 1 || row.Kind != "file.new-folder" || row.Phase != "queued" ||
		row.Scope.Generation != granted.Generation || row.Control != "cancel" {
		t.Fatalf("wrong active task for the scoped account: %+v", visible)
	}
	var stopped TaskStopResult
	if err := client.CallTool(ctx, TaskStopTool, remote.Workspace{}, TaskStopRequest{ID: row.ID}, &stopped); err != nil || !stopped.Requested {
		t.Fatalf("scoped cancel: %+v (%v)", stopped, err)
	}
	release()
	select {
	case err := <-outcome:
		if err == nil {
			t.Fatal("cancelled operation returned a successful receipt")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cancelled work reached disk: %v", err)
	}
	if err := client.CallTool(ctx, TaskListTool, remote.Workspace{}, struct{}{}, &visible); err != nil || len(visible.Tasks) != 0 {
		t.Fatalf("cancelled task remained in the snapshot: %+v (%v)", visible, err)
	}
}
