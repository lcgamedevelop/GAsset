package automation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type transferSettings struct {
	mu       sync.RWMutex
	path     string
	value    library.TransferPolicy
	defaults library.TransferPolicy
}

func openTransferSettings(state string, defaults library.TransferPolicy) (*transferSettings, error) {
	store := &transferSettings{path: filepath.Join(state, "transfer-policy.json"), value: defaults, defaults: defaults}
	data, err := os.ReadFile(store.path)
	if err == nil {
		if err := json.Unmarshal(data, &store.value); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return store, store.value.Validate()
}

func (s *transferSettings) policy() library.TransferPolicy {
	if s == nil {
		return library.DefaultTransferPolicy()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value
}

func (s *transferSettings) apply(ctx context.Context, revision string, value library.TransferPolicy) error {
	if err := value.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.value.Revision() {
		return library.ErrSourceRevision
	}
	err := library.ReplaceFileContext(ctx, s.path, func(file *os.File) error {
		encoder := json.NewEncoder(file)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	})
	if err == nil {
		s.value = value
	}
	return err
}

func (b *transferBroker) transferContext(ctx context.Context, revision string) (context.Context, error) {
	policy := b.settings.policy()
	if revision != "" && revision != policy.Revision() {
		return nil, library.ErrSourceRevision
	}
	return library.WithTransferPolicy(ctx, policy), nil
}
