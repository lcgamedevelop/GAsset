package thumbnails

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type demand struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	ref    previewSource
	source preparedPreview
}

type contentJob struct {
	life    context.Context
	cancel  context.CancelFunc
	key     string
	users   []*demand
	phase   Phase
	changed chan struct{}
	done    chan struct{}
	png     []byte
	err     error
}

func (s *Service) awaitRender(ctx context.Context, ref previewSource, source preparedPreview, update func(Phase)) ([]byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	user := &demand{ctx: ctx, cancel: cancel, ref: ref, source: source}

	var current *contentJob
	for {
		s.mu.Lock()
		if err := ctx.Err(); err != nil || s.closed {
			s.mu.Unlock()
			return nil, errors.Join(err, s.context.Err())
		}
		key := source.content
		current = s.jobs[key]
		if current != nil && current.life.Err() != nil {
			s.mu.Unlock()
			select {
			case <-current.done:
				continue
			case <-ctx.Done():
				return nil, context.Cause(ctx)
			}
		}
		if current == nil {
			life, cancelJob := context.WithCancel(s.context)
			current = &contentJob{key: key, life: life, cancel: cancelJob, done: make(chan struct{}), changed: make(chan struct{})}
			s.jobs[key] = current
			job := current
			s.workers.Go(func() { s.runRender(life, job) })
		}
		current.users = append(current.users, user)
		s.mu.Unlock()
		break
	}
	defer s.releaseDemand(current, user)

	var last Phase
	for {
		s.mu.Lock()
		phase, changed := current.phase, current.changed
		s.mu.Unlock()
		if update != nil && phase != "" && phase != last {
			update(phase)
		}
		last = phase
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-current.done:
			if cause := context.Cause(ctx); cause != nil {
				return nil, cause
			}
			return current.png, current.err
		case <-changed:
		}
	}
}

func (s *Service) releaseDemand(job *contentJob, user *demand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, demand := range job.users {
		if demand == user {
			job.users = append(job.users[:i], job.users[i+1:]...)
			break
		}
	}
	if len(job.users) == 0 {
		job.cancel()
	}
}

func (s *Service) runRender(ctx context.Context, job *contentJob) {
	defer func() {
		s.mu.Lock()
		close(job.done)
		if s.jobs[job.key] == job {
			delete(s.jobs, job.key)
		}
		s.mu.Unlock()
		job.cancel()
	}()
	first := s.liveDemand(job, nil)
	if first == nil {
		job.err = context.Canceled
		return
	}
	// An earlier attempt can finish during preparation. A reusable object
	// requires no task, even when this resource has no saved alias yet.
	if pixels, err := s.readStored(ctx, generatedStore, job.key, "", first.ref.bounds); err == nil {
		job.png = pixels
		return
	}
	scope := first.ref.session.TaskScope()
	spec := tasks.Spec{Scope: scope, Kind: "cache.thumbnail", Target: first.ref.entry.Name, Phase: string(Queued)}
	task := tasks.FromContext(s.context).StartShared(spec, func() { s.stopAll(job) }, s.taskProjection(job))
	defer task.Finish()
	s.setPhase(job, Queued)
	select {
	case s.renderSlots <- struct{}{}:
		defer func() { <-s.renderSlots }()
	case <-ctx.Done():
		job.err = ctx.Err()
		return
	}
	s.setPhase(job, Rendering)
	task.Update(string(Rendering), 0, 0)

	attempted := make(map[*demand]bool)
	for ctx.Err() == nil {
		next := s.liveDemand(job, attempted)
		if next == nil {
			break
		}
		attempted[next] = true
		pixels, err := s.renderAttempt(ctx, job, next)
		if err == nil {
			job.png, job.err = pixels, nil
			return
		}
		job.err = err
		if s.active(next.ref) && !errors.Is(err, errSourceChanged) {
			// Content or decoder failures apply to every equivalent snapshot.
			return
		}
		// The provider or workspace that owned this call retired. Try a
		// surviving, verified demand without adding a second task record.
	}
	if job.err == nil {
		job.err = context.Canceled
	}
}

func (s *Service) renderAttempt(ctx context.Context, job *contentJob, user *demand) ([]byte, error) {
	ref := user.ref
	end, err := ref.session.BeginWork()
	if err != nil {
		return nil, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ref.session.Context, cancel)
	defer stop()
	if err := s.verify(ctx, ref, user.source.alias.Markers); err != nil {
		return nil, err
	}
	pixels, err := s.render(ctx, ref, user.source)
	if err != nil {
		return nil, err
	}
	if !ValidPNG(pixels, ref.bounds) {
		return nil, errors.New("renderer exceeded the thumbnail pixel or byte budget")
	}
	meta := user.source.alias
	if err := s.verify(ctx, ref, meta.Markers); err != nil {
		return nil, err
	}
	meta.Revision = previewRevision(ref, job.key, meta.Markers)
	_ = s.publishStored(ctx, generatedStore, ref.session.Workspace.ID, ref.alias, job.key, meta, pixels, ref.epoch)
	return pixels, ctx.Err()
}

func (s *Service) liveDemand(job *contentJob, excluded map[*demand]bool) *demand {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range job.users {
		if !excluded[user] && user.ctx.Err() == nil && s.active(user.ref) {
			return user
		}
	}
	return nil
}

func (s *Service) setPhase(job *contentJob, phase Phase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.phase = phase
	close(job.changed)
	job.changed = make(chan struct{})
}

func (s *Service) stopAll(job *contentJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range job.users {
		user.cancel(ErrCancelled)
	}
	job.cancel()
}

func (s *Service) taskProjection(job *contentJob) tasks.Project {
	return func(row tasks.Record, allowed func(tasks.Record) bool) (tasks.Record, func(), bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, user := range job.users {
			if user.ctx.Err() != nil || !s.active(user.ref) {
				continue
			}
			ref := user.ref
			projected := row
			projected.Scope = ref.session.TaskScope()
			projected.Target, projected.Owner = ref.entry.Name, ref.access.Owner
			if allowed != nil && !allowed(projected) {
				continue
			}
			return projected, func() { s.stopScope(job, ref.access.Owner, ref.session.Scope()) }, true
		}
		// Host administration can still see a draining worker.
		if allowed == nil {
			row.Stopping = true
			return row, nil, true
		}
		return tasks.Record{}, nil, false
	}
}

func (s *Service) stopScope(job *contentJob, owner, workspace string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := false
	for _, user := range job.users {
		if user.ref.access.Owner == owner && user.ref.session.Scope() == workspace {
			user.cancel(ErrCancelled)
		}
		keep = keep || user.ctx.Err() == nil
	}
	if !keep {
		job.cancel()
	}
}
