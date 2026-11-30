package library

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

func (s *Session) TaskScope() tasks.Scope {
	return tasks.Scope{Workspace: s.Workspace.ID, Generation: s.Generation, Name: s.Workspace.Name}
}

func (s *Session) StartTask(ctx context.Context, spec tasks.Spec, stop func()) *tasks.Task {
	if s == nil || tasks.HasParent(ctx) {
		return nil
	}
	spec.Scope = s.TaskScope()
	if spec.Owner == "" {
		spec.Owner = tasks.Owner(ctx)
	}
	return tasks.FromContext(s.Context).Start(spec, stop)
}

func startFileTask(ctx context.Context, session *Session, action, target string) (context.Context, *tasks.Task, func()) {
	if session == nil || session.Context == nil || session.Context.Err() != nil || tasks.HasParent(ctx) {
		return ctx, nil, func() {}
	}
	run, cancel := context.WithCancel(ctx)
	stopSession := context.AfterFunc(session.Context, cancel)
	task := session.StartTask(run, tasks.Spec{Kind: "file." + action, Target: target, Phase: "queued"}, cancel)
	return run, task, func() {
		stopSession()
		cancel()
		task.Finish()
	}
}
