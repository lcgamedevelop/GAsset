package library

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const viewSessionIdle = 30 * time.Minute
const viewSessionLimit = 128

var ErrViewExpired = errors.New("stale_session")

type LogicalView struct {
	ID           string         `json:"view_session_id"`
	Revision     uint64         `json:"revision"`
	RepositoryID string         `json:"repo_id,omitempty"`
	Files        *FileViewState `json:"files,omitempty"`
}

type logicalViewEntry struct {
	LogicalView
	owner     sdk.OwnerRef
	expires   time.Time
	clipboard *FileViewClipboard
	paste     *FileViewPaste
}

// ViewSessions owns the logical views for a workspace grant and generation.
type ViewSessions struct {
	mu    sync.Mutex
	views map[string]logicalViewEntry
}

type viewSessionsKey struct{}

func WithViewSessions(ctx context.Context, views *ViewSessions) context.Context {
	return context.WithValue(ctx, viewSessionsKey{}, views)
}

func ViewSessionsFrom(ctx context.Context) *ViewSessions {
	views, _ := ctx.Value(viewSessionsKey{}).(*ViewSessions)
	return views
}

func (v *ViewSessions) Open() (LogicalView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	for id, entry := range v.views {
		if !now.Before(entry.expires) {
			delete(v.views, id)
		}
	}
	if len(v.views) >= viewSessionLimit {
		return LogicalView{}, errors.New("resource_exhausted")
	}
	if v.views == nil {
		v.views = make(map[string]logicalViewEntry)
	}
	view := LogicalView{ID: rand.Text(), Revision: 1}
	v.views[view.ID] = logicalViewEntry{LogicalView: view, expires: now.Add(viewSessionIdle)}
	return view, nil
}

func (v *ViewSessions) Read(id string) (LogicalView, error) {
	return v.change(id, nil)
}

func (v *ViewSessions) SelectRepository(id, repository string, owner sdk.OwnerRef) (LogicalView, error) {
	return v.change(id, func(entry *logicalViewEntry) error {
		if owner.ProviderID != "" && (repository != entry.RepositoryID || owner != entry.owner) {
			entry.RepositoryID, entry.owner = repository, owner
			entry.Revision++
		}
		return nil
	})
}

func (v *ViewSessions) change(id string, update func(*logicalViewEntry) error) (LogicalView, error) {
	if v == nil {
		return LogicalView{}, ErrViewExpired
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.views[id]
	now := time.Now()
	if !ok || !now.Before(entry.expires) {
		delete(v.views, id)
		return LogicalView{}, ErrViewExpired
	}
	if update != nil {
		if err := update(&entry); err != nil {
			return LogicalView{}, err
		}
	}
	entry.expires = now.Add(viewSessionIdle)
	v.views[id] = entry
	view := entry.LogicalView
	if view.Files != nil {
		files := view.Files.clone()
		view.Files = &files
	}
	return view, nil
}

func (v *ViewSessions) Close(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.views, id)
}

func (v *ViewSessions) RetireUnavailable(current func(sdk.OwnerRef) bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for id, entry := range v.views {
		changed := false
		if entry.owner.ProviderID != "" && !current(entry.owner) {
			entry.RepositoryID, entry.owner = "", sdk.OwnerRef{}
			changed = true
		}
		if entry.clipboard != nil && !current(entry.clipboard.Owner) {
			entry.clipboard = nil
			changed = true
		}
		if entry.paste != nil && !current(entry.paste.Owner) {
			entry.paste = nil
			changed = true
		}
		if changed {
			entry.Revision++
			v.views[id] = entry
		}
	}
}
