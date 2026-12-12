package plugins

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func (h *Host) ObserveCatalog(session *library.Session) {
	type queuedChange struct {
		owner  sdk.OwnerRef
		action string
		batch  library.CatalogChangeBatch
	}
	var mu sync.Mutex
	pending := make(map[string]queuedChange)
	ready := make(chan struct{}, 1)
	stop, err := session.SubscribeCatalogChanges(func(batch library.CatalogChangeBatch) {
		h.mu.RLock()
		packages := h.packages
		h.mu.RUnlock()
		mu.Lock()
		for _, pkg := range packages {
			if !pkg.Active() {
				continue
			}
			for _, subscription := range pkg.Subscriptions {
				change := pending[pkg.ID]
				if change.owner.Generation != pkg.Generation {
					change = queuedChange{owner: sdk.OwnerRef{ProviderID: pkg.ID, Generation: pkg.Generation, Scope: session.Scope()},
						action: subscription.Action}
				}
				change.batch.Merge(batch)
				pending[pkg.ID] = change
			}
		}
		hasWork := len(pending) != 0
		mu.Unlock()
		if hasWork {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		return
	}
	go func() {
		defer stop()
		for {
			select {
			case <-session.Context.Done():
				return
			case <-ready:
				mu.Lock()
				work := pending
				pending = make(map[string]queuedChange)
				mu.Unlock()
				for _, change := range work {
					if session.Context.Err() != nil {
						return
					}
					event := catalogEvent(session.Workspace.ID, change.batch)
					ctx, cancel := context.WithTimeout(session.Context, 5*time.Second)
					var result map[string]any
					_ = h.CallOwned(ctx, change.owner, change.action, event, &result, false)
					cancel()
				}
			}
		}
	}()
}

func catalogEvent(workspace string, batch library.CatalogChangeBatch) sdk.CatalogEvent {
	result := sdk.CatalogEvent{WorkspaceID: workspace, Generation: batch.Generation, Revision: batch.Revision}
	add := func(key library.MountedPathKey) {
		result.Changes = append(result.Changes, sdk.CatalogChange{RootID: key.RootID, Path: key.Relative})
	}
	for _, changed := range batch.Paths {
		add(changed.Path)
	}
	for _, keys := range [][]library.MountedPathKey{batch.LiveScopes, batch.FailedScopes, batch.RecoveryScopes} {
		for _, key := range keys {
			add(key)
		}
	}
	encoded, _ := json.Marshal(result)
	if len(encoded) > sdk.FrameLimit/2 {
		result.Changes, result.Refresh = nil, true
	}
	return result
}
