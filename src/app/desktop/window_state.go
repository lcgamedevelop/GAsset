package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type windowStateStore struct {
	path string
	mu   sync.Mutex
}

type windowPresentation struct {
	mygo.WindowState
	SidebarWidth *float32 `json:"sidebarWidth,omitempty"`
}

func (store *windowStateStore) read() (map[string]windowPresentation, error) {
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var states map[string]windowPresentation
	err = json.Unmarshal(data, &states)
	return states, err
}

func (store *windowStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	saved, err := store.read()
	if err != nil || saved == nil {
		return nil, err
	}
	states := make(map[string]mygo.WindowState, len(saved))
	for key, window := range saved {
		if window.Width > 0 && window.Height > 0 {
			states[key] = window.WindowState
		}
	}
	return states, nil
}

func (store *windowStateStore) SaveWindowStates(states map[string]mygo.WindowState) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	updated := make(map[string]windowPresentation, len(states))
	if len(states) > 0 {
		saved, _ := store.read()
		for key, window := range saved {
			if window.SidebarWidth != nil {
				updated[key] = windowPresentation{SidebarWidth: window.SidebarWidth}
			}
		}
		for key, geometry := range states {
			window := updated[key]
			window.WindowState = geometry
			updated[key] = window
		}
	}
	return store.write(updated)
}

func (store *windowStateStore) sidebarWidth(key string) (float32, bool) {
	store.mu.Lock()
	defer store.mu.Unlock()
	saved, err := store.read()
	width := saved[key].SidebarWidth
	if err != nil || width == nil || *width < 0 {
		return 0, false
	}
	return *width, true
}

func (store *windowStateStore) saveSidebarWidth(key string, width float32) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	saved, err := store.read()
	if err != nil {
		var invalidJSON *json.SyntaxError
		var invalidField *json.UnmarshalTypeError
		if !errors.As(err, &invalidJSON) && !errors.As(err, &invalidField) {
			return err
		}
		saved = nil
	}
	if saved == nil {
		saved = make(map[string]windowPresentation)
	}
	window := saved[key]
	window.SidebarWidth = &width
	saved[key] = window
	return store.write(saved)
}

func (store *windowStateStore) write(states map[string]windowPresentation) error {
	return library.ReplaceFile(store.path, func(file *os.File) error {
		return json.NewEncoder(file).Encode(states)
	})
}
