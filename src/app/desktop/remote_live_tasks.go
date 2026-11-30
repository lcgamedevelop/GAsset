package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type remoteTaskFeed struct {
	client   *remote.Client
	ctx      context.Context
	cancel   context.CancelFunc
	rows     []tasks.Record
	requests map[string]bool
}

func (d *Desktop) watchRemoteTasks(profile string, connection remoteConnection) {
	d.stopRemoteTaskFeed(profile)
	if !connection.canListTasks && !connection.canSyncPlan {
		return
	}
	connection.workspaces = slices.Clone(connection.workspaces)
	ctx, cancel := context.WithCancel(d.context)
	feed := &remoteTaskFeed{client: connection.client, ctx: ctx, cancel: cancel, requests: make(map[string]bool)}
	if d.remote.taskFeeds == nil {
		d.remote.taskFeeds = make(map[string]*remoteTaskFeed)
	}
	d.remote.taskFeeds[profile] = feed
	go func() {
		var previous []tasks.Record
		for ctx.Err() == nil {
			call, stop := context.WithTimeout(ctx, 3*time.Second)
			rows, err := readRemoteTaskRows(call, connection, previous)
			stop()
			if err != nil {
				rows = nil
			}
			if !slices.Equal(rows, previous) {
				previous = rows
				d.window.Update(func() {
					if !d.closing && d.remote.taskFeeds[profile] == feed {
						feed.rows = rows
						for id := range feed.requests {
							if !slices.ContainsFunc(feed.rows, func(row tasks.Record) bool { return row.ID == id }) {
								delete(feed.requests, id)
							}
						}
					}
				})
			}
			interval := 2 * time.Second
			if len(rows) > 0 {
				interval = time.Second
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

func readRemoteTaskRows(ctx context.Context, connection remoteConnection, previous []tasks.Record) ([]tasks.Record, error) {
	client := connection.client
	if connection.canListTasks {
		var snapshot automation.TaskListResult
		err := client.CallTool(ctx, automation.TaskListTool, remote.Workspace{}, struct{}{}, &snapshot)
		return snapshot.Tasks, err
	}
	var plans []automation.SyncPlanStatus
	if err := client.CallTool(ctx, "gasset.framework.sync.list", remote.Workspace{}, struct{}{}, &plans); err != nil {
		return nil, err
	}
	// Older hosts can place recent reviews ahead of a long-running plan.
	for _, active := range previous {
		if slices.ContainsFunc(plans, func(plan automation.SyncPlanStatus) bool { return plan.ID == active.ID }) {
			continue
		}
		var status automation.SyncPlanStatus
		if err := client.CallTool(ctx, "gasset.framework.sync.status", remote.Workspace{},
			map[string]string{"plan_id": active.ID}, &status); err == nil {
			plans = append(plans, status)
		}
	}
	var rows []tasks.Record
	for _, plan := range plans {
		var kind, phase string
		var done int64
		switch plan.State {
		case "comparing":
			kind, phase, done = "sync.compare", "comparing", plan.Scanned
		case "running":
			kind, phase = "sync.apply", "synchronizing"
		default:
			continue
		}
		target := plan.Endpoints.Destination
		scope := tasks.Scope{Workspace: target.WorkspaceID, Generation: target.Generation, Name: target.WorkspaceID}
		for _, workspace := range connection.workspaces {
			if workspace.ID == target.WorkspaceID {
				scope.Name = workspace.Name
				break
			}
		}
		rows = append(rows, tasks.Record{ID: plan.ID, Done: done,
			Spec: tasks.Spec{Kind: kind, Scope: scope, Target: target.Directory, Phase: phase, Unit: "items"}})
	}
	return rows, nil
}

func (d *Desktop) stopRemoteTaskFeed(profile string) {
	if feed := d.remote.taskFeeds[profile]; feed != nil {
		feed.cancel()
		delete(d.remote.taskFeeds, profile)
	}
}

func (d *Desktop) stopRemoteTask(feed *remoteTaskFeed, id string) {
	if feed.requests[id] {
		return
	}
	feed.requests[id] = true
	go func() {
		ctx, cancel := context.WithTimeout(feed.ctx, 3*time.Second)
		defer cancel()
		var result automation.TaskStopResult
		err := feed.client.CallTool(ctx, automation.TaskStopTool, remote.Workspace{}, automation.TaskStopRequest{ID: id}, &result)
		d.window.Update(func() {
			if err == nil && result.Requested {
				return
			}
			delete(feed.requests, id)
			if err != nil && feed.ctx.Err() == nil && !d.closing {
				d.remote.error = err
			}
		})
	}()
}

func (d *Desktop) startRemoteWork(view remoteBrowser, spec tasks.Spec, stop func()) *tasks.Task {
	if d.runtime == nil {
		return nil
	}
	spec.Scope = tasks.Scope{
		Workspace: view.workspace.ID, Generation: view.workspace.Generation,
		Name: view.profile.Name + " / " + view.workspace.Name,
	}
	spec.DesktopOnly = true
	return d.runtime.Tasks.Start(spec, stop)
}
