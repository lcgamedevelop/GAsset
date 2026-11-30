package documents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const DefaultHistoryLimit = 100

type HistoryDocument struct {
	Provider string
	Kind     string
	Renderer string
}

var historyDocuments = map[string]HistoryDocument{
	"artboards":      {"artboards", "artboard", "uipreview"},
	"class-diagrams": {"class-diagrams", "class", "mermaid"},
	"mind-maps":      {"mind-maps", "mindmap", "mermaid"},
}

func HistoryProvider(provider string) (HistoryDocument, bool) {
	document, ok := historyDocuments[provider]
	return document, ok
}

type HistoryPreference struct {
	Limit    int    `json:"limit"`
	Revision uint64 `json:"revision"`
}

type historySettingsRecord struct {
	Version int `json:"version"`
	HistoryPreference
}

type historySettingsEntry struct {
	value   HistoryPreference
	problem error
}

type HistorySettings struct {
	mu       sync.RWMutex
	stateDir string
	entries  map[string]historySettingsEntry
}

func OpenHistorySettings(stateDir string) *HistorySettings {
	store := &HistorySettings{stateDir: stateDir, entries: make(map[string]historySettingsEntry, len(historyDocuments))}
	for provider := range historyDocuments {
		store.entries[provider] = loadHistorySettings(stateDir, provider)
	}
	return store
}

func loadHistorySettings(stateDir, provider string) historySettingsEntry {
	entry := historySettingsEntry{value: HistoryPreference{Limit: DefaultHistoryLimit, Revision: 1}}
	data, err := (library.Root{Path: stateDir}).ReadBounded(context.Background(), historySettingsFile(provider), 4096)
	if errors.Is(err, os.ErrNotExist) {
		return entry
	}
	if err != nil {
		entry.problem = err
		return entry
	}
	var record historySettingsRecord
	if json.Unmarshal(data, &record) != nil || record.Version != 1 || record.Revision == 0 || !validHistoryLimit(record.Limit) {
		entry.problem = errors.New("invalid or unsupported document history settings")
		return entry
	}
	entry.value = record.HistoryPreference
	return entry
}

func historySettingsFile(provider string) string { return provider + "-settings.json" }

func validHistoryLimit(limit int) bool { return limit >= 1 && limit <= library.MaxDocumentHistoryLimit }

func (s *HistorySettings) Snapshot(provider string) (HistoryPreference, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[provider]
	if !ok {
		return HistoryPreference{}, errors.New("unknown document history provider")
	}
	return entry.value, entry.problem
}

func (s *HistorySettings) Configure(ctx context.Context, provider string, limit int, expected uint64) (HistoryPreference, error) {
	if !validHistoryLimit(limit) {
		return HistoryPreference{}, errors.New("document history limit must be from 1 to 1000")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[provider]
	if !ok || expected != entry.value.Revision {
		return HistoryPreference{}, errors.New("document history settings changed; reload before saving")
	}
	if entry.problem == nil && limit == entry.value.Limit {
		return entry.value, ctx.Err()
	}
	value := HistoryPreference{Limit: limit, Revision: expected + 1}
	err := library.ReplaceFileContext(ctx, filepath.Join(s.stateDir, historySettingsFile(provider)), func(file *os.File) error {
		return json.NewEncoder(file).Encode(historySettingsRecord{Version: 1, HistoryPreference: value})
	})
	if err != nil {
		return HistoryPreference{}, err
	}
	s.entries[provider] = historySettingsEntry{value: value}
	return value, nil
}
