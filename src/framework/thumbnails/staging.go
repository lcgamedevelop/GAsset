package thumbnails

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
)

const stagePrefix = "preview-"

func (s *Service) stageDirectory(create bool) (*os.Root, error) {
	return s.openCacheDirectory(filepath.Join("cache", "thumbnails", "staging"), create)
}

func (s *Service) openStage(workspace string) (*os.Root, func(), error) {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	root, err := s.stageDirectory(true)
	if err != nil {
		return nil, nil, err
	}
	name := stagePrefix + rand.Text()
	if err := root.Mkdir(name, 0o700); err != nil {
		root.Close()
		return nil, nil, err
	}
	slot, err := root.OpenRoot(name)
	if err != nil {
		root.RemoveAll(name)
		root.Close()
		return nil, nil, err
	}
	s.stages[name] = workspace
	cleanup := func() {
		s.stageMu.Lock()
		defer s.stageMu.Unlock()
		slot.Close()
		root.RemoveAll(name)
		root.Close()
		delete(s.stages, name)
	}
	return slot, cleanup, nil
}

func (s *Service) repairStages(ctx context.Context) {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	dir, err := s.stageDirectory(false)
	if err != nil {
		return
	}
	defer dir.Close()
	sub, err := dir.Open(".")
	if err != nil {
		return
	}
	defer sub.Close()
	entries, err := sub.ReadDir(-1)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		name := entry.Name()
		if _, active := s.stages[name]; !active && entry.IsDir() && strings.HasPrefix(name, stagePrefix) {
			_ = dir.RemoveAll(name)
		}
	}
}

func (s *Service) stageCount(workspace string) int {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	var result int
	for _, scope := range s.stages {
		if scope == workspace {
			result++
		}
	}
	return result
}
