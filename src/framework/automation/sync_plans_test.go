package automation

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

func TestHostSyncPlanPagesRunAndReopens(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	state, source, destination := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(folder, name, body string) {
		t.Helper()
		target := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(source, "version.bin", "old\x00")
	write(source, "nested/new.bin", "new\x00")
	write(source, "conflict.bin", "source")
	write(destination, "version.bin", "old\x00")
	write(destination, "local-only.bin", "retained")
	write(destination, "conflict.bin", "destination")
	runtime, err := host.Open(ctx, state, "unused", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	from, err := runtime.Store.Add("Source", []string{source})
	if err != nil {
		t.Fatal(err)
	}
	to, err := runtime.Store.Add("Destination", []string{destination})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Settings: runtime.Store, Token: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Administration: true,
		Remote: &RemoteHost{ServerID: "sync-fixture", AccountID: "fixture-account", StateDirectory: state,
			OpenWorkspace: func(ctx context.Context, id string) (*library.Session, error) {
				return runtime.Session(ctx, id, nil)
			},
			Status: func() HostStatus { return HostStatus{StateDirectory: state} }}}
	start := func() (*Server, *remote.Client) {
		t.Helper()
		server, err := StartHost(runtime.Context, runtime.Files, runtime.Providers, true, opts)
		if err != nil {
			t.Fatal(err)
		}
		client, _, err := remote.ConnectLocal(ctx, server.Grant.Endpoint, server.Grant.Token, remote.Identity{})
		if err != nil {
			_ = server.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close(); _ = server.Close() })
		return server, client
	}
	open := func(client *remote.Client, value library.Workspace) WorkspaceFolder {
		t.Helper()
		workspace, err := client.OpenWorkspace(ctx, value.ID)
		if err != nil {
			t.Fatal(err)
		}
		return WorkspaceFolder{WorkspaceID: value.ID, Generation: workspace.Generation, RootID: value.Roots[0].ID}
	}
	server, client := start()
	call := func(method string, input, output any) {
		t.Helper()
		if err := client.CallTool(ctx, "gasset.framework.sync."+method, remote.Workspace{}, input, output); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	wait := func(id string, states ...string) SyncPlanStatus {
		t.Helper()
		for ctx.Err() == nil {
			var status SyncPlanStatus
			call("status", syncPlanHandle{id}, &status)
			for _, expected := range states {
				if status.State == expected {
					return status
				}
			}
			if status.State == "failed" || status.State == "canceled" || status.State == "complete" || status.State == "paused" {
				t.Fatalf("unexpected state: %+v", status)
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal(ctx.Err())
		return SyncPlanStatus{}
	}
	hostStatus, err := client.HostStatus(ctx)
	if err != nil || hostStatus.TransferPolicy == nil {
		t.Fatalf("read settings: %+v %v", hostStatus, err)
	}
	policy := *hostStatus.TransferPolicy
	policy.SmallBatchMinFiles, policy.SmallBatchMaxFiles, policy.ComparisonMaxEntries = 2, 4, 32
	_, err = client.SetHostTransferPolicy(ctx, hostStatus.TransferPolicy.Revision(), policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SetHostTransferPolicy(ctx, hostStatus.TransferPolicy.Revision(), policy); err == nil {
		t.Fatal("accepted a stale settings revision")
	}
	endpoints := SyncPlanRequest{Source: open(client, from), Destination: open(client, to)}
	owner := client.Identity().AccountID + ":" + client.Identity().GrantRevision
	targetSession, err := runtime.Session(ctx, to.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := tasks.Spec{Scope: targetSession.TaskScope(),
		SourceWorkspace: from.ID, Kind: "sync.apply", Phase: "synchronizing", Owner: owner, Control: "pause"}
	paused := make(chan struct{})
	active := runtime.Tasks.Start(spec, func() { close(paused) })
	active.Update("synchronizing", 2, 4)
	spec.Owner = "another-grant"
	foreign := runtime.Tasks.Start(spec, func() { t.Error("stopped another grant's task") })
	var live TaskListResult
	if err := client.CallTool(ctx, TaskListTool, remote.Workspace{}, struct{}{}, &live); err != nil {
		t.Fatal(err)
	}
	activeRow := ""
	for _, row := range live.Tasks {
		if row.Kind == "sync.apply" {
			if activeRow != "" || row.Scope.Generation != endpoints.Destination.Generation || row.Done != 2 || row.Control != "pause" {
				t.Fatalf("unexpected active sync task: %+v", row)
			}
			activeRow = row.ID
		}
	}
	if activeRow == "" {
		t.Fatal("task list did not return the current grant's active sync")
	}
	for _, row := range runtime.Tasks.Snapshot() {
		if row.Kind == "sync.apply" && row.ID != activeRow {
			var rejected TaskStopResult
			stopErr := client.CallTool(ctx, TaskStopTool, remote.Workspace{}, TaskStopRequest{ID: row.ID}, &rejected)
			if stopErr != nil || rejected.Requested {
				t.Fatalf("another grant stopped an active task: %+v (%v)", rejected, stopErr)
			}
		}
	}
	var stopped TaskStopResult
	if err := client.CallTool(ctx, TaskStopTool, remote.Workspace{}, TaskStopRequest{ID: activeRow}, &stopped); err != nil || !stopped.Requested {
		t.Fatalf("pause active attempt: %+v (%v)", stopped, err)
	}
	select {
	case <-paused:
	default:
		t.Fatal("the pause did not reach the owning attempt")
	}
	active.Finish()
	foreign.Finish()
	var first SyncPlanStatus
	call("plan", endpoints, &first)
	first = wait(first.ID, "ready")
	if first.Counts["new"] != 2 || first.Counts["identical"] != 1 || first.Counts["conflict"] != 1 ||
		first.Counts["destination_only"] != 1 || first.Bytes != 4 || first.KeepBothFiles != 1 || first.KeepBothBytes != 6 {
		t.Fatalf("comparison: %+v", first)
	}
	var page SyncPlanPage
	call("plan_page", SyncPlanPageRequest{ID: first.ID, Limit: 2}, &page)
	if len(page.Items) != 2 || page.NextCursor == "" || page.Items[0].Path != "conflict.bin" {
		t.Fatalf("first page: %+v", page)
	}
	cursor := page.NextCursor
	page = SyncPlanPage{}
	call("plan_page", SyncPlanPageRequest{ID: first.ID, Cursor: cursor, Limit: 2}, &page)
	if len(page.Items) != 2 || page.Items[0].Path != "nested" {
		t.Fatalf("next page: %+v", page)
	}

	// Reopening the host clears its in-memory jobs and SQLite connection.
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	server, client = start()
	saved, err := client.HostStatus(ctx)
	if err != nil || saved.TransferPolicy == nil || *saved.TransferPolicy != policy {
		t.Fatalf("settings did not survive the restart: %+v %v", saved, err)
	}
	var accepted SyncPlanStatus
	call("run", SyncPlanRunRequest{ID: first.ID}, &accepted)
	first = wait(first.ID, "complete")
	if first.Outcomes["committed"] != 2 {
		t.Fatalf("first run: %+v", first)
	}

	write(source, "version.bin", "updated\x00")
	endpoints = SyncPlanRequest{Source: open(client, from), Destination: open(client, to)}
	var second SyncPlanStatus
	call("plan", endpoints, &second)
	second = wait(second.ID, "ready")
	if second.Counts["updated"] != 1 || second.Counts["new"] != 0 {
		t.Fatalf("incremental comparison: %+v", second)
	}
	call("run", SyncPlanRunRequest{ID: second.ID}, &accepted)
	second = wait(second.ID, "complete")
	if second.Outcomes["committed"] != 1 {
		t.Fatalf("incremental run: %+v", second)
	}
	page = SyncPlanPage{}
	updatedPage := SyncPlanPageRequest{ID: second.ID, Comparison: "updated"}
	call("plan_page", updatedPage, &page)
	if len(page.Items) != 1 || page.Items[0].UndoToken == "" {
		t.Fatalf("replacement did not record its receipt: %+v", page)
	}
	originalReceipt := page.Items[0]
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := openSyncPlanStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate interruption after the shared file journal completed but before
	// the plan recorded the work's outcome.
	_, err = store.db.Execute(ctx, "UPDATE sync_items SET outcome='running',operation='',undo='' WHERE plan=? AND path=?", second.ID, originalReceipt.Path)
	if err == nil {
		_, err = store.db.Execute(ctx, "UPDATE sync_plans SET state='running' WHERE id=?", second.ID)
	}
	closeErr := store.db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("prepare interrupted plan: %v (%v)", err, closeErr)
	}
	_, client = start()
	wait(second.ID, "paused")
	call("run", SyncPlanRunRequest{ID: second.ID}, &accepted)
	wait(second.ID, "complete")
	page = SyncPlanPage{}
	call("plan_page", updatedPage, &page)
	if len(page.Items) != 1 || page.Items[0] != originalReceipt {
		t.Fatalf("resume lost the original replacement receipt: %+v", page)
	}
	endpoints = SyncPlanRequest{Source: open(client, from), Destination: open(client, to)}
	for relative, expected := range map[string]string{
		"version.bin": "updated\x00", "nested/new.bin": "new\x00", "local-only.bin": "retained", "conflict.bin": "destination",
	} {
		data, err := os.ReadFile(filepath.Join(destination, relative))
		if err != nil || string(data) != expected {
			t.Fatalf("result %s: %q %v", relative, data, err)
		}
	}
	var third SyncPlanStatus
	call("plan", endpoints, &third)
	third = wait(third.ID, "ready")
	if third.Bytes != 0 || third.Counts["new"] != 0 || third.Counts["updated"] != 0 {
		t.Fatalf("repeated comparison transferred bytes: %+v", third)
	}
	var canceled struct {
		Canceled bool `json:"canceled"`
	}
	call("cancel", syncPlanHandle{third.ID}, &canceled)
	if !canceled.Canceled {
		t.Fatal("cancellation was not recorded")
	}
	wait(third.ID, "canceled")
	if err := client.CallTool(ctx, "gasset.framework.sync.run", remote.Workspace{}, SyncPlanRunRequest{ID: third.ID}, &accepted); err == nil {
		t.Fatal("canceled sync plan was allowed to run")
	}
	var listed []SyncPlanStatus
	call("list", struct{}{}, &listed)
	if len(listed) != 3 {
		t.Fatalf("recent plans: %+v", listed)
	}

	sourceScope := remote.Workspace{ID: endpoints.Source.WorkspaceID, Generation: endpoints.Source.Generation, Open: true}
	sourceRoot := remote.Root{ID: endpoints.Source.RootID, AllowedPaths: []string{""}}
	nested := remote.Entry{}
	for nested.AssetID == 0 {
		page, err := client.Browse(ctx, sourceScope, sourceRoot, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Entries {
			if entry.Name == "nested" {
				nested = entry
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	request := WorkspaceTransferRequest{Source: endpoints.Source, Destination: endpoints.Destination,
		AssetID: nested.AssetID, Revision: nested.Revision, Action: library.Copy, KeepBoth: true, RequestID: rand.Text()}
	var copied WorkspaceTransferResult
	if err := client.CallTool(ctx, workspaceTransferTool, remote.Workspace{}, request, &copied); err != nil ||
		copied.State != "copied" || copied.UndoToken == "" || copied.Path == "nested" {
		t.Fatalf("cross-workspace copy: %+v (%v)", copied, err)
	}
	sourceHandle, err := os.Open(filepath.Join(source, "nested"))
	if err != nil {
		t.Fatal(err)
	}
	// Read the identity from the open handle before the source path is moved.
	formerSource, statErr := sourceHandle.Stat()
	identityCloseErr := sourceHandle.Close()
	if statErr != nil || identityCloseErr != nil {
		t.Fatalf("capture source identity: stat %v, close %v", statErr, identityCloseErr)
	}
	request.Action, request.RequestID = library.Move, rand.Text()
	var moved WorkspaceTransferResult
	if err := client.CallTool(ctx, workspaceTransferTool, remote.Workspace{}, request, &moved); err != nil ||
		moved.State != "moved" || !moved.Native || moved.UndoToken == "" || moved.Path == "nested" {
		t.Fatalf("cross-workspace move: %+v (%v)", moved, err)
	}
	onDisk, err := os.Stat(filepath.Join(destination, moved.Path))
	if err != nil || !os.SameFile(formerSource, onDisk) {
		t.Fatalf("native move lost its original file identity: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, "nested")); !os.IsNotExist(err) {
		t.Fatalf("move source still exists: %v", err)
	}
	var replayed WorkspaceTransferResult
	if err := client.CallTool(ctx, workspaceTransferTool, remote.Workspace{}, request, &replayed); err != nil || replayed != moved {
		t.Fatalf("move receipt replay: %+v (%v)", replayed, err)
	}
	undo := WorkspaceMoveUndoRequest{Source: request.Source, Destination: request.Destination, OperationID: moved.UndoToken}
	wrong := undo
	wrong.Destination.Directory = "nested"
	var restored library.Receipt
	const undoTool = "gasset.framework.file.workspace_move_undo"
	if err := client.CallTool(ctx, undoTool, remote.Workspace{}, wrong, &restored); err == nil {
		t.Fatal("move undo accepted a different directory")
	}
	if err := client.CallTool(ctx, undoTool, remote.Workspace{}, undo, &restored); err != nil ||
		restored.Path != "nested" || restored.UndoToken == "" {
		t.Fatalf("cross-workspace undo: %+v (%v)", restored, err)
	}
	onDisk, err = os.Stat(filepath.Join(source, "nested"))
	if err != nil || !os.SameFile(formerSource, onDisk) {
		t.Fatalf("undo lost the original file identity: %v", err)
	}
	undo.OperationID = restored.UndoToken
	if err := client.CallTool(ctx, undoTool, remote.Workspace{}, undo, &restored); err != nil || restored.Path != moved.Path {
		t.Fatalf("cross-workspace redo: %+v (%v)", restored, err)
	}
}
