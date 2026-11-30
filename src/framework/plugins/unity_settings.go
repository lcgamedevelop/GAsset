package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const unitySettingsFile = "unity-settings.json"
const unityOwner = "gasset.types.unity"
const MaxUnityPatterns = 64

type UnitySettings struct {
	AutoDetect bool     `json:"auto_detect_projects"`
	AutoIgnore bool     `json:"auto_apply_ignores"`
	Patterns   []string `json:"default_ignore_patterns"`
}

type unitySettingsRecord struct {
	Version  int           `json:"version"`
	Revision uint64        `json:"revision"`
	Settings UnitySettings `json:"settings"`
}

type UnityService struct {
	mu       sync.RWMutex
	stateDir string
	host     *Host
	settings UnitySettings
	revision uint64
	problem  error
	sessions map[*library.Session]struct{}
}

func DefaultUnitySettings() UnitySettings {
	return UnitySettings{true, true, []string{"/[Ll]ibrary/", "/[Tt]emp/", "/[Oo]bj/", "/[Ll]ogs/"}}
}

func openUnityService(stateDir string, host *Host) *UnityService {
	s := &UnityService{stateDir: stateDir, host: host, settings: DefaultUnitySettings(), revision: 1, sessions: make(map[*library.Session]struct{})}
	data, err := (library.Root{Path: stateDir}).ReadBounded(context.Background(), unitySettingsFile, 512<<10)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err != nil {
		s.problem = err
		return s
	}
	var record unitySettingsRecord
	if json.Unmarshal(data, &record) != nil || record.Version != 1 || record.Revision == 0 {
		s.problem = errors.New("invalid or unsupported Unity settings")
		return s
	}
	if err := validateUnitySettings(record.Settings); err != nil {
		s.problem = err
		return s
	}
	s.settings, s.revision = record.Settings, record.Revision
	return s
}

func validateUnitySettings(value UnitySettings) error {
	if value.Patterns == nil || len(value.Patterns) > MaxUnityPatterns {
		return errors.New("Unity settings require up to 64 ignore patterns")
	}
	for _, pattern := range value.Patterns {
		if strings.TrimSpace(pattern) == "" || len(pattern) > 1024 || strings.ContainsAny(pattern, "\x00\r\n") {
			return errors.New("invalid Unity ignore pattern")
		}
	}
	return nil
}

func (s *UnityService) Settings() (UnitySettings, uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	settings := s.settings
	settings.Patterns = slices.Clone(settings.Patterns)
	return settings, s.revision, s.problem
}

func (s *UnityService) Configure(ctx context.Context, settings UnitySettings, expected uint64) error {
	if err := validateUnitySettings(settings); err != nil {
		return err
	}
	s.mu.Lock()
	if expected != s.revision {
		s.mu.Unlock()
		return errors.New("Unity settings changed; refresh before saving")
	}
	record := unitySettingsRecord{1, s.revision + 1, settings}
	err := library.ReplaceFileContext(ctx, filepath.Join(s.stateDir, unitySettingsFile), func(file *os.File) error {
		return json.NewEncoder(file).Encode(record)
	})
	if err != nil {
		s.mu.Unlock()
		return err
	}
	reclassify := s.settings.AutoDetect != settings.AutoDetect
	settings.Patterns = slices.Clone(settings.Patterns)
	s.settings, s.revision, s.problem = settings, record.Revision, nil
	sessions := make([]*library.Session, 0, len(s.sessions))
	for session := range s.sessions {
		sessions = append(sessions, session)
	}
	s.mu.Unlock()
	if reclassify {
		for _, session := range sessions {
			session.Refresh()
		}
	}
	return nil
}
