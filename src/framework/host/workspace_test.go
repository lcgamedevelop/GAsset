package host

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
)

func TestCloseWorkspaceDrainsAndReopensRegisteredSession(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := Open(t.Context(), t.TempDir(), executable, documents.Compilers{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	workspace, err := runtime.Store.Add("Fixture", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first, err := runtime.Session(ctx, workspace.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	end, err := first.BeginWork()
	if err != nil {
		t.Fatal(err)
	}
	active := true
	defer func() {
		if active {
			end()
		}
	}()
	closed := make(chan error, 1)
	go func() { closed <- runtime.CloseWorkspace(workspace.ID) }()
	select {
	case <-first.Context.Done():
	case <-ctx.Done():
		t.Fatal("closing did not cancel the current session")
	}
	if stop, err := first.BeginWork(); err == nil {
		stop()
		t.Fatal("closing session admitted new work")
	}
	select {
	case err := <-closed:
		t.Fatalf("session closed before draining: %v", err)
	default:
	}
	end()
	active = false
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("session did not finish after the last work lease ended")
	}
	second, err := runtime.Session(ctx, workspace.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Scope() == second.Scope() || second.Workspace.ID != workspace.ID || second.Context.Err() != nil {
		t.Fatal("reopened workspace did not get a live, independent session")
	}
}
