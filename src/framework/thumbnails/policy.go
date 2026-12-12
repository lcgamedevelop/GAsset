package thumbnails

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const (
	policyFileName          = "cache-settings.json"
	MinQuotaBytes     int64 = 1 << 20
	MaxQuotaBytes     int64 = 1 << 50
	MinCleanupSeconds       = 30
	MaxCleanupSeconds       = 86400
	MaxRetentionDays        = 3650
)

type Policy struct {
	QuotaBytes              int64 `json:"quota_bytes,string"`
	AutoCleanup             bool  `json:"auto_cleanup"`
	GeneratedRetentionDays  int   `json:"generated_retention_days"`
	DownloadedRetentionDays int   `json:"downloaded_retention_days"`
	IntervalSeconds         int   `json:"cleanup_interval_seconds"`
}

type policyFile struct {
	Version int    `json:"version"`
	Policy  Policy `json:"policy"`
}

func DefaultPolicy() Policy {
	return Policy{QuotaBytes: 1 << 30, IntervalSeconds: 300, GeneratedRetentionDays: 30, DownloadedRetentionDays: 7}
}

func loadPolicy(path string) (Policy, error) {
	defaults := DefaultPolicy()
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	file := policyFile{Policy: defaults}
	if err := json.Unmarshal(body, &file); err != nil {
		return defaults, err
	}
	if file.Version != 1 {
		return defaults, errors.New("unsupported cache settings version")
	}
	if err := file.Policy.validate(); err != nil {
		return defaults, err
	}
	return file.Policy, nil
}

func (p Policy) validate() error {
	if p.GeneratedRetentionDays < 1 || p.DownloadedRetentionDays < 1 ||
		p.GeneratedRetentionDays > MaxRetentionDays || p.DownloadedRetentionDays > MaxRetentionDays {
		return errors.New("thumbnail retention must be between 1 and 3650 whole days")
	}
	if p.QuotaBytes < MinQuotaBytes || p.QuotaBytes > MaxQuotaBytes {
		return errors.New("cache quota is outside the supported range")
	}
	if p.IntervalSeconds < MinCleanupSeconds || p.IntervalSeconds > MaxCleanupSeconds {
		return errors.New("cache cleanup interval must be between 30 and 86400 seconds")
	}
	return nil
}

func (s *Service) Policy() Policy {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	return s.policy
}

func (s *Service) PolicyError() error {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	return s.policyError
}

func (s *Service) Configure(ctx context.Context, next Policy) error {
	return s.UpdatePolicy(ctx, func(Policy) Policy { return next })
}

func (s *Service) UpdatePolicy(ctx context.Context, edit func(Policy) Policy) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	next := edit(s.policy)
	if err := next.validate(); err != nil {
		return err
	}
	if err := s.context.Err(); err != nil {
		return err
	}
	if err := library.ReplaceFileContext(ctx, filepath.Join(s.stateDir, policyFileName), func(file *os.File) error {
		return json.NewEncoder(file).Encode(policyFile{Version: 1, Policy: next})
	}); err != nil {
		return err
	}
	s.policy, s.policyError = next, nil
	select {
	case s.policyChanged <- struct{}{}:
	default:
	}
	return nil
}

// Track gives periodic maintenance only the live, exact workspace sessions.
func (s *Service) Track(session *library.Session) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	for id, tracked := range s.workspaces {
		if tracked.Context.Err() != nil {
			delete(s.workspaces, id)
		}
	}
	s.workspaces[session.Workspace.ID] = session
}

func (s *Service) maintain() {
	s.repairStages(s.context)
	s.sweepStores(s.context)
	for s.context.Err() == nil {
		policy := s.Policy()
		timer := time.NewTimer(time.Duration(policy.IntervalSeconds) * time.Second)
		select {
		case <-s.context.Done():
		case <-s.policyChanged:
			s.sweepStores(s.context)
		case <-timer.C:
			s.sweepStores(s.context)
			if policy.AutoCleanup {
				s.enforceWorkspaceQuotas()
			}
		}
		timer.Stop()
	}
}

func (s *Service) enforceWorkspaceQuotas() {
	s.cacheMu.Lock()
	targets := make([]*library.Session, 0, len(s.workspaces))
	for id, session := range s.workspaces {
		if session.Context.Err() == nil {
			targets = append(targets, session)
		} else {
			delete(s.workspaces, id)
		}
	}
	s.cacheMu.Unlock()
	for _, session := range targets {
		_, _ = s.Clean(s.context, session, true)
	}
}
