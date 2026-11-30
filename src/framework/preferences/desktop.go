package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

const desktopVersion = 1
const desktopFileName = "desktop-settings.json"

const (
	MinRowSize      = 24
	MaxRowSize      = 40
	DefaultRowSize  = 26
	MinTileSize     = 100
	MaxTileSize     = 220
	DefaultTileSize = 138
)

type NumberFormat string

const (
	CompactNumbers NumberFormat = "compact"
	GroupedNumbers NumberFormat = "grouped"
)

type FileTableAlignment string

const (
	FileTableStart  FileTableAlignment = "start"
	FileTableCenter FileTableAlignment = "center"
	FileTableEnd    FileTableAlignment = "end"
)

type ConflictPolicy string

const (
	AskConflicts      ConflictPolicy = "ask"
	KeepBothConflicts ConflictPolicy = "keep_both"
	SkipConflicts     ConflictPolicy = "skip"
)

type InternalDropAction string

const (
	MoveOnInternalDrop InternalDropAction = "move"
	CopyOnInternalDrop InternalDropAction = "copy"
)

type FileOpenMode string

const (
	OpenInSystemApplication FileOpenMode = "SystemApp"
	OpenInFileInformation   FileOpenMode = "Preview"
)

type Desktop struct {
	StartupPage        string               `json:"startupPage"`
	WindowClose        string               `json:"windowClose"`
	FileLayout         string               `json:"fileLayout"`
	FileOpen           FileOpenMode         `json:"fileOpen"`
	PathCompletion     bool                 `json:"pathCompletion"`
	ShowHidden         bool                 `json:"showHidden"`
	ConfirmTrash       bool                 `json:"confirmTrash"`
	FileInfoOnHover    bool                 `json:"fileInfoOnHover"`
	Language           string               `json:"language"`
	Theme              string               `json:"theme"`
	FontSize           int                  `json:"fontSize"`
	RowSize            int                  `json:"rowSize"`
	FileTableAlignment FileTableAlignment   `json:"fileTableAlignment"`
	TileSize           int                  `json:"tileSize"`
	NumberFormat       NumberFormat         `json:"numberFormat,omitempty"`
	NameConflict       ConflictPolicy       `json:"nameConflict,omitempty"`
	InternalDrop       InternalDropAction   `json:"internalDrop,omitempty"`
	Terminal           Terminal             `json:"terminal"`
	Shortcuts          *shortcuts.Overrides `json:"-"`
}

type desktopFile struct {
	Version   int                 `json:"version"`
	Values    Desktop             `json:"values"`
	Shortcuts map[string][]string `json:"shortcuts,omitempty"`
}

var desktopFontSizes = []int{12, 13, 14, 15, 16, 18, 20, 22}

func DefaultDesktop() Desktop {
	return Desktop{
		StartupPage: "app", WindowClose: "quit", FileLayout: "Details",
		FileOpen: OpenInSystemApplication, PathCompletion: true, ConfirmTrash: true, FileInfoOnHover: true,
		Language: "zh-Hans", Theme: "light", FontSize: 13, NumberFormat: CompactNumbers,
		RowSize: DefaultRowSize, FileTableAlignment: FileTableStart, TileSize: DefaultTileSize,
		NameConflict: AskConflicts, InternalDrop: MoveOnInternalDrop, Terminal: defaultTerminal(),
	}
}

func (value Desktop) validate() error {
	for _, field := range []struct {
		value, name string
		options     []string
	}{
		{value.StartupPage, "startup page", []string{"app", "files", "artboards", "class-diagrams", "mind-maps", "git"}},
		{value.WindowClose, "window close behavior", []string{"quit", "minimize"}},
		{value.FileLayout, "file layout", []string{"Details", "Grid", "Tree", "Columns"}},
		{value.Language, "interface language", []string{"en", "zh-Hans"}},
		{value.Theme, "theme", []string{"light", "dark", "system"}},
	} {
		if !slices.Contains(field.options, field.value) {
			return fmt.Errorf("unknown %s %q", field.name, field.value)
		}
	}
	if !slices.Contains(desktopFontSizes, value.FontSize) {
		return fmt.Errorf("unsupported interface font size %d", value.FontSize)
	}
	if value.NumberFormat != CompactNumbers && value.NumberFormat != GroupedNumbers {
		return fmt.Errorf("unknown number format %q", value.NumberFormat)
	}
	switch value.FileTableAlignment {
	case FileTableStart, FileTableCenter, FileTableEnd:
	default:
		return fmt.Errorf("unknown file table alignment %q", value.FileTableAlignment)
	}
	if value.RowSize < MinRowSize || value.RowSize > MaxRowSize ||
		value.TileSize < MinTileSize || value.TileSize > MaxTileSize {
		return errors.New("unsupported file view size")
	}
	switch value.NameConflict {
	case "", AskConflicts, KeepBothConflicts, SkipConflicts:
	default:
		return fmt.Errorf("unknown name conflict policy %q", value.NameConflict)
	}
	switch value.InternalDrop {
	case "", MoveOnInternalDrop, CopyOnInternalDrop:
	default:
		return fmt.Errorf("unknown internal drop action %q", value.InternalDrop)
	}
	switch value.FileOpen {
	case OpenInSystemApplication, OpenInFileInformation:
	default:
		return fmt.Errorf("unknown file open mode %q", value.FileOpen)
	}
	return value.Terminal.validate()
}

func LoadDesktop(stateDir string) (Desktop, error) {
	file := desktopFile{Values: DefaultDesktop()}
	data, err := os.ReadFile(filepath.Join(stateDir, desktopFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return file.Values, nil
	}
	if err != nil {
		return file.Values, err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return DefaultDesktop(), fmt.Errorf("read desktop settings: %w", err)
	}
	if file.Version != desktopVersion {
		return DefaultDesktop(), fmt.Errorf("unsupported desktop settings version %d", file.Version)
	}
	file.Values.Shortcuts, err = (*shortcuts.Overrides)(nil).Apply(shortcuts.Patch{Bindings: file.Shortcuts})
	if err != nil {
		return DefaultDesktop(), fmt.Errorf("read shortcuts: %w", err)
	}
	file.Values = file.Values.normalized()
	if err := file.Values.validate(); err != nil {
		return DefaultDesktop(), err
	}
	return file.Values, nil
}

func (value Desktop) normalized() Desktop {
	if value.NameConflict == "" {
		value.NameConflict = AskConflicts
	}
	if value.InternalDrop == "" {
		value.InternalDrop = MoveOnInternalDrop
	}
	return value
}

func SaveDesktop(ctx context.Context, stateDir string, value Desktop) error {
	if err := value.validate(); err != nil {
		return err
	}
	path := filepath.Join(stateDir, desktopFileName)
	return library.ReplaceFileContext(ctx, path, func(file *os.File) error {
		return json.NewEncoder(file).Encode(desktopFile{Version: desktopVersion, Values: value, Shortcuts: value.Shortcuts.EncodedOverrides()})
	})
}

var workspaceFeaturePages = map[string]string{
	"gasset.explorer.files":            "files",
	"gasset.ui.preview.workspace":      "artboards",
	"gasset.diagram.class.workspace":   "class-diagrams",
	"gasset.diagram.mindmap.workspace": "mind-maps",
	"gasset.git.workspace":             "git",
}

func PageForWorkspaceFeature(feature string) string {
	return workspaceFeaturePages[feature]
}

func WorkspaceFeatureForPage(page string) string {
	for feature, choice := range workspaceFeaturePages {
		if choice == page {
			return feature
		}
	}
	return ""
}
