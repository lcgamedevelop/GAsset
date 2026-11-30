package library

import (
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
)

type sourceChangeSubscription struct {
	root, directory string
	changed         func()
}

// SubscribeSourceChanges reports batches of possible changes to a mounted source.
// The callback runs on the existing watcher and should schedule any blocking work.
// Hints can cover other sources in the same directory. Read a physical revision
// before acting on a hint. One callback already in delivery may outlive unsubscribe.
func (s *Session) SubscribeSourceChanges(rootID, relative string, changed func()) (unsubscribe func(), err error) {
	if changed == nil || !validIgnorePath(relative) || !filepath.IsLocal(filepath.FromSlash(relative)) {
		return nil, errors.New("invalid mounted source subscription")
	}
	if rootID == "" || !slices.ContainsFunc(s.Workspace.Roots, func(root Root) bool {
		return root.ID == rootID && root.Path != ""
	}) {
		return nil, errors.New("subscription root is outside the workspace")
	}
	subscription := &sourceChangeSubscription{root: rootID, directory: path.Dir(relative), changed: changed}
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	if err := s.Context.Err(); err != nil {
		return nil, err
	}
	if s.sourceChanges == nil {
		s.sourceChanges = make(map[*sourceChangeSubscription]struct{})
	}
	s.sourceChanges[subscription] = struct{}{}
	return func() {
		s.sourceMu.Lock()
		delete(s.sourceChanges, subscription)
		s.sourceMu.Unlock()
	}, nil
}

func (s *Session) notifySourceChanges(root string, events []mygo.FileEvent) {
	s.sourceMu.Lock()
	var callbacks []func()
	for subscription := range s.sourceChanges {
		if subscription.root != root {
			continue
		}
		for _, event := range events {
			directory := event.Path
			if directory == "." || directory == subscription.directory || strings.HasPrefix(subscription.directory, directory+"/") {
				callbacks = append(callbacks, subscription.changed)
				break
			}
		}
	}
	s.sourceMu.Unlock()
	for _, changed := range callbacks {
		if s.Context.Err() != nil {
			return
		}
		changed()
	}
}
