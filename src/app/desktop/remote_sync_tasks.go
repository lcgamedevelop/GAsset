package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type remoteSyncSource struct {
	profile string
	client  *remote.Client
	folder  automation.WorkspaceFolder
}

type remoteSyncReview struct {
	profile                 string
	client                  *remote.Client
	status                  automation.SyncPlanStatus
	page                    automation.SyncPlanPage
	cursors                 []string
	filter                  string
	open, loading, keepBoth bool
	request                 uint64
	err                     error
}

func describeRemoteTasks(ctx context.Context, client *remote.Client, workspaces []remote.Workspace) remoteConnection {
	connection := remoteConnection{client: client, workspaces: workspaces}
	if client == nil {
		return connection
	}
	connection.recoverable, _ = client.RecoverableTransfers()
	tools, err := client.Tools(ctx, remote.Workspace{})
	if err != nil {
		return connection
	}
	for _, tool := range tools {
		switch tool.Name {
		case "gasset.framework.sync.list":
			connection.canSyncPlan = true
		case "gasset.framework.sync.run":
			connection.canRunSync = true
		case automation.TaskListTool:
			connection.canListTasks = true
		case "gasset.framework.file.workspace_transfer":
			connection.canWorkspaceTransfer = true
		}
	}
	if connection.canSyncPlan {
		_ = client.CallTool(ctx, "gasset.framework.sync.list", remote.Workspace{}, struct{}{}, &connection.syncPlans)
	}
	return connection
}

func (d *Desktop) setRemoteRecoverable(profile string, client *remote.Client, jobs []remote.RecoverableTransfer) {
	if connection := d.remote.connections[profile]; connection.client == client {
		connection.recoverable = jobs
		d.remote.connections[profile] = connection
	}
}

func (d *Desktop) storeRemoteSyncStatus(profile string, client *remote.Client, status automation.SyncPlanStatus) {
	if connection := d.remote.connections[profile]; connection.client == client {
		if index := slices.IndexFunc(connection.syncPlans, func(old automation.SyncPlanStatus) bool { return old.ID == status.ID }); index >= 0 {
			connection.syncPlans[index] = status
		} else {
			connection.syncPlans = append([]automation.SyncPlanStatus{status}, connection.syncPlans...)
			connection.syncPlans = connection.syncPlans[:min(len(connection.syncPlans), 8)]
		}
		d.remote.connections[profile] = connection
	}
}

func syncFolder(view remoteBrowser) automation.WorkspaceFolder {
	return automation.WorkspaceFolder{WorkspaceID: view.workspace.ID, Generation: view.workspace.Generation,
		RootID: view.root.ID, Directory: view.directory}
}

func (d *Desktop) remoteSyncLocation(profile string, folder automation.WorkspaceFolder) string {
	name := folder.WorkspaceID
	for _, workspace := range d.remote.connections[profile].workspaces {
		if workspace.ID == folder.WorkspaceID {
			name = workspace.Name
			break
		}
	}
	root := folder.RootID
	for _, view := range d.remote.views {
		if view.profile.ID != profile || view.workspace.ID != folder.WorkspaceID {
			continue
		}
		for _, candidate := range view.roots {
			if candidate.ID == folder.RootID {
				root = candidate.Name
				break
			}
		}
		break
	}
	location := name + " / " + root
	if folder.Directory != "" {
		location += "/" + folder.Directory
	}
	return location
}

func remoteSyncLabel(c *ui.Context, key string) string { return appLabel(c, "remote.sync."+key) }

func (d *Desktop) remoteSyncControl(c *ui.Context, view remoteBrowser) {
	state := &d.remote
	connection := state.connections[view.profile.ID]
	if view.root.ID == "" || (!connection.canSyncPlan && len(connection.recoverable) == 0) {
		return
	}
	folder, source := syncFolder(view), state.syncSource
	compatible := connection.canSyncPlan && source.client == connection.client && source.folder != folder
	shellRow(c.Key("remote-sync"), remoteSyncLabel(c, "menu"), nil, false).Disabled(state.busy).
		PopoverMenuButton(func(menu *ui.Menu) {
			if connection.canSyncPlan && menu.Item(remoteSyncLabel(c, "set_source")).ID("sync-source").Chosen() {
				d.window.Update(func() { state.syncSource = remoteSyncSource{view.profile.ID, connection.client, folder} })
			}
			if compatible && menu.Item(remoteSyncLabel(c, "compare_here")).ID("sync-target").Chosen() {
				d.window.Update(func() { d.startRemoteSyncPlan(source, connection, folder) })
			}
			if source.profile == view.profile.ID && source.client == connection.client &&
				menu.Item(remoteSyncLabel(c, "clear_source")).ID("sync-clear").Chosen() {
				d.window.Update(func() { state.syncSource = remoteSyncSource{} })
			}
			if menu.Item(appLabel(c, "tasks.open")).ID("sync-tasks").Chosen() {
				d.window.Update(func() { d.tasks.show = true })
			}
			if menu.Item(remoteSyncLabel(c, "recovery")).ID("sync-recovery").Chosen() {
				d.window.Update(func() { d.openRemoteRecovery(view.profile.ID) })
			}
		})
}

func (d *Desktop) startRemoteSyncPlan(source remoteSyncSource, connection remoteConnection, target automation.WorkspaceFolder) {
	client := connection.client
	request := automation.SyncPlanRequest{Source: source.folder, Destination: target}
	d.remoteAction(func(ctx context.Context) func() {
		var status automation.SyncPlanStatus
		err := client.CallTool(ctx, "gasset.framework.sync.plan", remote.Workspace{}, request, &status)
		return func() {
			if err != nil {
				d.remote.error = err
				return
			}
			d.storeRemoteSyncStatus(source.profile, client, status)
			d.openRemoteSyncReview(source.profile, client, status)
		}
	})
}

func (d *Desktop) openRemoteSyncReview(profile string, client *remote.Client, status automation.SyncPlanStatus) {
	review := &remoteSyncReview{profile: profile, client: client, status: status, open: true, cursors: []string{""}}
	d.remote.syncReview, d.tasks.show = review, false
	d.remote.recoveryOpen = false
	d.loadRemoteSyncReview(review, "", nil)
}

func (d *Desktop) loadRemoteSyncReview(review *remoteSyncReview, action string, input any) {
	if d.closing || !review.open || review.loading || d.remote.connections[review.profile].client != review.client {
		return
	}
	review.loading = true
	review.request++
	sequence := review.request
	request := automation.SyncPlanPageRequest{
		ID: review.status.ID, Cursor: review.cursors[len(review.cursors)-1], Comparison: review.filter,
	}
	go func() {
		ctx, cancel := context.WithTimeout(d.context, 30*time.Second)
		defer cancel()
		var status automation.SyncPlanStatus
		var page automation.SyncPlanPage
		var err error
		if action != "" {
			var result any
			err = review.client.CallTool(ctx, "gasset.framework.sync."+action, remote.Workspace{}, input, &result)
		}
		if err == nil {
			err = review.client.CallTool(ctx, "gasset.framework.sync.status", remote.Workspace{},
				map[string]string{"plan_id": request.ID}, &status)
		}
		if err == nil && (status.State == "ready" || status.State == "paused" || status.State == "complete" || status.State == "running" || status.State == "canceled") {
			err = review.client.CallTool(ctx, "gasset.framework.sync.plan_page", remote.Workspace{}, request, &page)
		}
		d.window.Update(func() {
			review.loading = false
			review.err = err
			if status.ID != "" {
				review.status = status
				d.storeRemoteSyncStatus(review.profile, review.client, status)
			}
			if err == nil {
				review.page = page
			}
			if err == nil && (status.State == "comparing" || status.State == "running" || action == "pause" || action == "cancel") &&
				d.remote.syncReview == review && review.open {
				time.AfterFunc(2*time.Second, func() {
					d.window.Update(func() {
						if d.remote.syncReview == review && sequence == review.request {
							d.loadRemoteSyncReview(review, "", nil)
						}
					})
				})
			}
		})
	}()
}

func (d *Desktop) remoteSyncTasks(c *ui.Context) {
	for _, profile := range d.remote.profiles {
		if d.remote.recoveryProfile != "" && d.remote.recoveryProfile != profile.ID {
			continue
		}
		connection := d.remote.connections[profile.ID]
		for _, job := range connection.recoverable {
			ui.Row(c.Key(profile.ID + "-recovery-" + job.ID)).Padding(4).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, profile.Name+" / "+job.Name).SingleLine()
					direction := "download"
					if job.Upload {
						direction = "upload"
					}
					ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, direction), byteSize(job.Confirmed))).Wrap()
				})
				if d.remote.recoveryBusy == job.ID {
					ui.Button(c, remoteSyncLabel(c, "pause")).Disabled(d.remote.recoveryStop == nil).OnClick(func() {
						if d.remote.recoveryStop != nil {
							d.remote.recoveryStop()
						}
					})
				} else {
					ui.Button(c, remoteSyncLabel(c, "resume")).Disabled(d.remote.recoveryBusy != "" || d.remote.busy).
						OnClick(func() { d.runRemoteRecovery(profile, connection.client, job, false) })
					ui.Button(c, remoteSyncLabel(c, "discard")).Disabled(d.remote.recoveryBusy != "" || d.remote.busy).
						OnClick(func() { d.runRemoteRecovery(profile, connection.client, job, true) })
				}
			})
		}
		for _, plan := range connection.syncPlans {
			ui.Row(c.Key(profile.ID + "-plan-" + plan.ID)).Padding(4).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, profile.Name+" / "+d.remoteSyncLocation(profile.ID, plan.Endpoints.Destination)).SingleLine()
					ui.Text(c, remoteSyncLabel(c, "state."+plan.State))
				})
				ui.Button(c, remoteSyncLabel(c, "review")).OnClick(func() {
					d.openRemoteSyncReview(profile.ID, connection.client, plan)
				})
			})
		}
	}
}

func (d *Desktop) openRemoteRecovery(profile string) {
	state := &d.remote
	connection := state.connections[profile]
	if d.closing || connection.client == nil {
		return
	}
	state.recoveryOpen, state.recoveryProfile, state.recoveryError = true, profile, nil
	d.remoteAction(func(ctx context.Context) func() {
		jobs, jobsErr := connection.client.RecoverableTransfers()
		var plans []automation.SyncPlanStatus
		var plansErr error
		if connection.canSyncPlan {
			plansErr = connection.client.CallTool(ctx, "gasset.framework.sync.list", remote.Workspace{}, struct{}{}, &plans)
		}
		return func() {
			current := state.connections[profile]
			if current.client != connection.client {
				return
			}
			if jobsErr == nil {
				current.recoverable = jobs
			}
			if plansErr == nil {
				current.syncPlans = plans
			}
			state.connections[profile] = current
			state.recoveryError = errors.Join(jobsErr, plansErr)
		}
	})
}

func (d *Desktop) remoteRecoveryDialog(c *ui.Context) {
	state := &d.remote
	ui.Modal(c.Key("remote-sync-recovery"), &state.recoveryOpen, func() {
		width, height := c.Size()
		ui.Column(c).Width(min(680, max(280, width-40))).Padding(18).Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, remoteSyncLabel(c, "recovery")).Bold().Grow(1)
				ui.Button(c, appLabel(c, "modal.close")).OnClick(func() { state.recoveryOpen = false })
			})
			if state.recoveryError != nil {
				ui.Text(c, state.recoveryError.Error()).Wrap().TextColor(c.Theme().Danger)
			}
			connection := state.connections[state.recoveryProfile]
			if len(connection.recoverable) == 0 && len(connection.syncPlans) == 0 {
				ui.Text(c, remoteSyncLabel(c, "recovery_empty")).Wrap().TextColor(c.Theme().TextMuted)
				return
			}
			ui.Scroll(c).MaxHeight(min(440, height-130)).Children(func() { d.remoteSyncTasks(c) })
		})
	})
}

func (d *Desktop) runRemoteRecovery(profile remote.Profile, client *remote.Client, job remote.RecoverableTransfer, discard bool) {
	if d.closing || d.remote.busy || d.remote.recoveryBusy != "" || d.remote.connections[profile.ID].client != client {
		return
	}
	ctx, cancel := context.WithCancel(d.context)
	d.remote.recoveryBusy, d.remote.recoveryStop = job.ID, cancel
	kind, phase, control := "transfer.download", "transferring", "pause"
	var stop func() = cancel
	if job.Upload {
		kind = "transfer.upload"
	}
	if discard {
		kind, phase, control, stop = "transfer.discard", "cleaning", "", nil
	}
	view := remoteBrowser{profile: profile, workspace: remote.Workspace{ID: job.WorkspaceID, Name: job.WorkspaceID}}
	for _, candidate := range d.remote.connections[profile.ID].workspaces {
		if candidate.ID == job.WorkspaceID {
			view.workspace = candidate
			break
		}
	}
	live := d.startRemoteWork(view, tasks.Spec{Kind: kind, Target: job.Name, Phase: phase, Unit: "bytes", Control: control}, stop)
	go func() {
		defer cancel()
		defer live.Finish()
		workspace, err := client.OpenWorkspace(ctx, job.WorkspaceID)
		if err == nil && discard {
			err = client.DiscardRecoverableTransfer(ctx, workspace, job.ID)
		} else if err == nil {
			_, err = client.ResumeRecoverableTransfer(ctx, workspace, job.ID, func(done, total int64) {
				live.Update("transferring", done, total)
			})
		}
		jobs, listErr := client.RecoverableTransfers()
		d.window.Update(func() {
			d.remote.recoveryBusy, d.remote.recoveryStop = "", nil
			if listErr == nil {
				d.setRemoteRecoverable(profile.ID, client, jobs)
			}
			if !errors.Is(err, context.Canceled) {
				d.remote.recoveryError, d.remote.error = err, err
			}
		})
	}()
}

func (d *Desktop) remoteSyncReviewDialog(c *ui.Context) {
	review := d.remote.syncReview
	if review == nil {
		return
	}
	ui.Modal(c.Key("remote-sync-review"), &review.open, func() {
		width, _ := c.Size()
		ui.Column(c).Width(650).MaxWidth(max(width-36, 0)).Padding(20).Gap(8).Children(func() {
			status := review.status
			ui.Text(c, remoteSyncLabel(c, "review")).Bold()
			ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, "source"), d.remoteSyncLocation(review.profile, status.Endpoints.Source))).Wrap()
			ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, "destination"), d.remoteSyncLocation(review.profile, status.Endpoints.Destination))).Wrap()
			ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, "progress"), remoteSyncLabel(c, "state."+status.State), status.Scanned)).Wrap()
			if len(status.Counts) > 0 {
				bytes := status.Bytes
				if status.State == "ready" && review.keepBoth || status.KeepBoth {
					bytes += status.KeepBothBytes
				}
				ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, "summary"), status.Counts["new"], status.Counts["updated"],
					status.Counts["identical"], status.Counts["conflict"]+status.Counts["case_conflict"],
					status.Counts["destination_only"], status.Counts["unknown"], byteSize(bytes))).Wrap()
			}
			if len(status.Outcomes) > 0 {
				ui.Text(c, fmt.Sprintf(remoteSyncLabel(c, "outcomes"), status.Outcomes["committed"]+status.Outcomes["verified"],
					status.Outcomes["failed"]+status.Outcomes["verification_pending"])).Wrap()
			}
			if status.Problem != "" {
				ui.Text(c, status.Problem).Wrap().TextColor(c.Theme().Danger)
			}
			if review.err != nil {
				ui.Text(c, review.err.Error()).Wrap().TextColor(c.Theme().Danger)
			}
			d.remoteSyncReviewPage(c, review)
			d.remoteSyncReviewActions(c, review)
		})
	})
}

func (d *Desktop) remoteSyncReviewPage(c *ui.Context, review *remoteSyncReview) {
	if review.status.Counts == nil && len(review.page.Items) == 0 {
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		filter := remoteSyncLabel(c, "class."+review.filter)
		shellRow(c.Key("remote-sync-filter"), filter, nil, false).Disabled(review.loading).
			PopoverMenuButton(func(menu *ui.Menu) {
				for _, value := range []string{"", "new", "updated", "identical", "conflict", "case_conflict", "destination_only", "unknown"} {
					if menu.Item(remoteSyncLabel(c, "class."+value)).ID("sync-class-" + value).Checked(review.filter == value).Chosen() {
						d.window.Update(func() {
							review.filter, review.cursors = value, []string{""}
							d.loadRemoteSyncReview(review, "", nil)
						})
					}
				}
			})
		ui.Spacer(c)
		ui.Button(c, remoteSyncLabel(c, "previous")).Disabled(review.loading || len(review.cursors) < 2).OnClick(func() {
			review.cursors = review.cursors[:len(review.cursors)-1]
			d.loadRemoteSyncReview(review, "", nil)
		})
		ui.Button(c, remoteSyncLabel(c, "next")).Disabled(review.loading || review.page.NextCursor == "").OnClick(func() {
			review.cursors = append(review.cursors, review.page.NextCursor)
			d.loadRemoteSyncReview(review, "", nil)
		})
	})
	ui.Scroll(c).MaxHeight(240).Children(func() {
		for _, item := range review.page.Items {
			ui.Row(c.Key(item.Path)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, item.Path).Grow(1).MinWidth(0).SingleLine()
				state := "class." + item.State
				if item.Outcome != "" {
					state = "outcome." + item.Outcome
				}
				ui.Text(c, remoteSyncLabel(c, state)).SingleLine()
			})
		}
	})
}

func (d *Desktop) remoteSyncReviewActions(c *ui.Context, review *remoteSyncReview) {
	status := review.status
	canRun := d.remote.connections[review.profile].canRunSync
	if canRun && status.State == "ready" && status.KeepBothFiles > 0 {
		ui.Checkbox(c.Key("sync-keep-both"), &review.keepBoth, filesLabel(c, "option.keep_both"))
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		handle := map[string]string{"plan_id": status.ID}
		if status.State == "ready" || status.State == "paused" || status.State == "running" || status.State == "comparing" {
			ui.Button(c, appLabel(c, "cancel")).Disabled(review.loading).
				OnClick(func() { d.loadRemoteSyncReview(review, "cancel", handle) })
		}
		if canRun && status.State == "running" {
			ui.Button(c, remoteSyncLabel(c, "pause")).Disabled(review.loading).
				OnClick(func() { d.loadRemoteSyncReview(review, "pause", handle) })
		}
		if review.err != nil {
			ui.Button(c, appLabel(c, "remote.refresh")).Disabled(review.loading).
				OnClick(func() { d.loadRemoteSyncReview(review, "", nil) })
		}
		ui.Spacer(c)
		ui.Button(c, appLabel(c, "modal.close")).OnClick(func() { review.open = false })
		hasContent := status.Counts["new"]+status.Counts["updated"] > 0 ||
			review.keepBoth && status.KeepBothFiles > 0
		if canRun && (status.State == "paused" || status.State == "ready" && hasContent) {
			label := "run"
			if status.State == "paused" {
				label = "resume"
			}
			ui.PrimaryButton(c, remoteSyncLabel(c, label)).Disabled(review.loading).OnClick(func() {
				request := automation.SyncPlanRunRequest{ID: status.ID}
				if status.State == "ready" {
					keepBoth := review.keepBoth
					request.KeepBoth = &keepBoth
				}
				d.loadRemoteSyncReview(review, "run", request)
			})
		}
	})
}
