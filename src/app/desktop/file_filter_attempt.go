package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

const (
	workspaceTaskRunning   = "running"
	workspaceTaskCancelled = "cancelled"
	workspaceTaskFailed    = "failed"
	workspaceTaskCompleted = "succeeded"
)

type fileFilterAttempt struct {
	kind, state string
	problem     error
	retry       func()
	canRetry    func() bool
}

func (task *fileFilterAttempt) finish(err error) {
	task.problem = nil
	switch {
	case errors.Is(err, context.Canceled):
		task.state = workspaceTaskCancelled
	case err != nil:
		task.state, task.problem = workspaceTaskFailed, err
	default:
		task.state = workspaceTaskCompleted
	}
}

func (task *fileFilterAttempt) retryAvailable() bool {
	return (task.state == workspaceTaskFailed || task.state == workspaceTaskCancelled) &&
		task.retry != nil && (task.canRetry == nil || task.canRetry())
}

func (d *Desktop) runFileFilterAttempt(session *library.Session, owner *sessionOpen, task *fileFilterAttempt,
	retry func(), work func(context.Context) (func() error, error), finished func(error)) {
	task.retry = retry
	end, err := session.BeginWork()
	if err != nil {
		task.finish(err)
		return
	}
	ctx, cancel := context.WithCancel(session.Context)
	task.state = workspaceTaskRunning
	live := session.StartTask(ctx, tasks.Spec{Kind: task.kind, Phase: "preparing"}, cancel)
	go func() {
		publish, err := work(ctx)
		live.Finish()
		end()
		d.window.Update(func() {
			defer cancel()
			id := session.Workspace.ID
			if d.closing || d.sessions[id] != owner || owner.fileFilters.attempt != task {
				return
			}
			if stopped := ctx.Err(); stopped != nil {
				err = stopped
			} else if d.retiringWorkspace == id {
				err = context.Canceled
			} else if err == nil {
				err = publish()
			}
			task.finish(err)
			if err == nil {
				owner.fileFilters.attempt = nil
			}
			finished(err)
		})
	}()
}
