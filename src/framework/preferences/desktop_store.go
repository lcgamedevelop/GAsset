package preferences

import (
	"context"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

// DesktopPatch describes a partial update. An omitted field keeps its current value.
type DesktopPatch struct {
	StartupPage        *string             `json:"startupPage,omitempty"`
	WindowClose        *string             `json:"windowClose,omitempty"`
	FileLayout         *string             `json:"fileLayout,omitempty"`
	FileOpen           *FileOpenMode       `json:"fileOpen,omitempty"`
	PathCompletion     *bool               `json:"pathCompletion,omitempty"`
	ShowHidden         *bool               `json:"showHidden,omitempty"`
	ConfirmTrash       *bool               `json:"confirmTrash,omitempty"`
	FileInfoOnHover    *bool               `json:"fileInfoOnHover,omitempty"`
	Language           *string             `json:"language,omitempty"`
	Theme              *string             `json:"theme,omitempty"`
	FontSize           *int                `json:"fontSize,omitempty"`
	RowSize            *int                `json:"rowSize,omitempty"`
	FileTableAlignment *FileTableAlignment `json:"fileTableAlignment,omitempty"`
	TileSize           *int                `json:"tileSize,omitempty"`
	NumberFormat       *NumberFormat       `json:"numberFormat,omitempty"`
	NameConflict       *ConflictPolicy     `json:"nameConflict,omitempty"`
	InternalDrop       *InternalDropAction `json:"internalDrop,omitempty"`
	Terminal           *TerminalPatch      `json:"terminal,omitempty"`
	Shortcuts          *shortcuts.Patch    `json:"shortcuts,omitempty"`
}

type TerminalPatch struct {
	Position    *string `json:"position,omitempty"`
	Shell       *string `json:"shell,omitempty"`
	Directory   *string `json:"directory,omitempty"`
	Theme       *string `json:"theme,omitempty"`
	Font        *string `json:"font,omitempty"`
	FontSize    *int    `json:"fontSize,omitempty"`
	LineHeight  *int    `json:"lineHeight,omitempty"`
	CellWidth   *int    `json:"cellWidth,omitempty"`
	ScrollSpeed *int    `json:"scrollSpeed,omitempty"`
	CopySelect  *bool   `json:"copySelect,omitempty"`
	Cursor      *string `json:"cursor,omitempty"`
	Blink       *bool   `json:"blink,omitempty"`
	Scrollback  *int    `json:"scrollbackMiB,omitempty"`
}

// DesktopChanges extracts the ordinary edited fields from a saved snapshot.
// Shortcut editors submit action-level patches.
func DesktopChanges(before, after Desktop) DesktopPatch {
	var patch DesktopPatch
	patch.transfer(&after, before, true)
	if before.Terminal != after.Terminal {
		patch.Terminal = &TerminalPatch{}
		patch.Terminal.transfer(&after.Terminal, before.Terminal, true)
	}
	return patch
}

func (patch *DesktopPatch) transfer(value *Desktop, before Desktop, diff bool) {
	transferSetting(&value.StartupPage, before.StartupPage, &patch.StartupPage, diff)
	transferSetting(&value.WindowClose, before.WindowClose, &patch.WindowClose, diff)
	transferSetting(&value.FileLayout, before.FileLayout, &patch.FileLayout, diff)
	transferSetting(&value.FileOpen, before.FileOpen, &patch.FileOpen, diff)
	transferSetting(&value.PathCompletion, before.PathCompletion, &patch.PathCompletion, diff)
	transferSetting(&value.ShowHidden, before.ShowHidden, &patch.ShowHidden, diff)
	transferSetting(&value.ConfirmTrash, before.ConfirmTrash, &patch.ConfirmTrash, diff)
	transferSetting(&value.FileInfoOnHover, before.FileInfoOnHover, &patch.FileInfoOnHover, diff)
	transferSetting(&value.Language, before.Language, &patch.Language, diff)
	transferSetting(&value.Theme, before.Theme, &patch.Theme, diff)
	transferSetting(&value.FontSize, before.FontSize, &patch.FontSize, diff)
	transferSetting(&value.RowSize, before.RowSize, &patch.RowSize, diff)
	transferSetting(&value.FileTableAlignment, before.FileTableAlignment, &patch.FileTableAlignment, diff)
	transferSetting(&value.TileSize, before.TileSize, &patch.TileSize, diff)
	transferSetting(&value.NumberFormat, before.NumberFormat, &patch.NumberFormat, diff)
	transferSetting(&value.NameConflict, before.NameConflict, &patch.NameConflict, diff)
	transferSetting(&value.InternalDrop, before.InternalDrop, &patch.InternalDrop, diff)
}

func (patch *TerminalPatch) transfer(value *Terminal, before Terminal, diff bool) {
	transferSetting(&value.Position, before.Position, &patch.Position, diff)
	transferSetting(&value.Shell, before.Shell, &patch.Shell, diff)
	transferSetting(&value.Directory, before.Directory, &patch.Directory, diff)
	transferSetting(&value.Theme, before.Theme, &patch.Theme, diff)
	transferSetting(&value.Font, before.Font, &patch.Font, diff)
	transferSetting(&value.FontSize, before.FontSize, &patch.FontSize, diff)
	transferSetting(&value.LineHeight, before.LineHeight, &patch.LineHeight, diff)
	transferSetting(&value.CellWidth, before.CellWidth, &patch.CellWidth, diff)
	transferSetting(&value.ScrollSpeed, before.ScrollSpeed, &patch.ScrollSpeed, diff)
	transferSetting(&value.CopySelect, before.CopySelect, &patch.CopySelect, diff)
	transferSetting(&value.Cursor, before.Cursor, &patch.Cursor, diff)
	transferSetting(&value.Blink, before.Blink, &patch.Blink, diff)
	transferSetting(&value.Scrollback, before.Scrollback, &patch.Scrollback, diff)
}

// In diff mode the functions collect the changed fields. In apply mode they
// merge a submitted patch onto the latest snapshot.
func transferSetting[T comparable](value *T, before T, patch **T, diff bool) {
	if diff {
		if *value != before {
			updated := *value
			*patch = &updated
		}
	} else if *patch != nil {
		*value = **patch
	}
}

// DesktopStore is owned by the application runtime and shared by native
// settings and MCP. Persist before publishing the new snapshot.
type DesktopStore struct {
	mu        sync.RWMutex
	directory string
	value     Desktop
	err       error
	changed   func()
}

func OpenDesktop(stateDir string) *DesktopStore {
	value, err := LoadDesktop(stateDir)
	return &DesktopStore{directory: stateDir, value: value, err: err}
}

func (s *DesktopStore) Snapshot() (Desktop, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value, s.err
}

func (s *DesktopStore) OnChanged(notify func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = notify
}

func (s *DesktopStore) Configure(ctx context.Context, patch DesktopPatch) (Desktop, error) {
	s.mu.Lock()
	current := s.value
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return current, err
	}
	value := current
	patch.transfer(&value, Desktop{}, false)
	if patch.Terminal != nil {
		patch.Terminal.transfer(&value.Terminal, Terminal{}, false)
	}
	if patch.Shortcuts != nil {
		next, err := current.Shortcuts.Apply(*patch.Shortcuts)
		if err != nil {
			s.mu.Unlock()
			return current, err
		}
		value.Shortcuts = next
	}
	value = value.normalized()
	if value == current {
		s.mu.Unlock()
		return current, ctx.Err()
	}
	if err := SaveDesktop(ctx, s.directory, value); err != nil {
		s.mu.Unlock()
		return current, err
	}
	s.value = value
	notify := s.changed
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
	return value, nil
}
