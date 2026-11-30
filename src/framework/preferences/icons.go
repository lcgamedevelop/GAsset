package preferences

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
)

const iconDirectoryName = "custom-icons"
const iconIndexName = "index.json"

type IconGroup struct {
	ID    string
	Roles []string
}

var iconGroups = []IconGroup{
	{"files", []string{"folder", "file", "image", "box", "audio", "animation", "document.mindmap", "document.class", "document.artboard"}},
	{"settings", []string{"settings", "settings.general", "settings.localization", "settings.appearance",
		"settings.shortcuts", "settings.files", "settings.ignored", "settings.workspaces", "settings.preview",
		"settings.cache", "settings.tasks", "settings.remote_host", "settings.remote_client", "settings.automation",
		"settings.terminal", "settings.plugins"}},
	{"toolbar", []string{"back", "forward", "up", "refresh", "search", "filter", "list", "grid", "tree", "columns",
		"split", "horizontal", "expand", "plus", "close", "more", "info", "edit", "trash", "copy", "move",
		"link", "check", "layers", "git", "pin", "down", "right", "visible", "hidden", "undo", "save"}},
}

func IconGroups() []IconGroup {
	groups := make([]IconGroup, len(iconGroups))
	for i, group := range iconGroups {
		groups[i] = IconGroup{ID: group.ID, Roles: slices.Clone(group.Roles)}
	}
	return groups
}

func isIconRole(id string) bool {
	return slices.ContainsFunc(iconGroups, func(group IconGroup) bool { return slices.Contains(group.Roles, id) })
}

type IconOverride struct {
	ID         string      `json:"id"`
	SourceName string      `json:"source_name"`
	Artwork    IconArtwork `json:"-"`
}

type IconArtwork = media.IconArtwork

type IconSettings struct {
	Revision  string         `json:"revision"`
	Overrides []IconOverride `json:"overrides"`
}

type storedIcon struct {
	ID         string `json:"id"`
	SourceName string `json:"source_name"`
	File       string `json:"file"`
}

type iconIndex struct {
	Version   int          `json:"version"`
	Revision  uint64       `json:"revision"`
	Overrides []storedIcon `json:"overrides"`
}

type iconSnapshot struct {
	index   iconIndex
	preview map[string]IconOverride
	problem error
	invalid bool
}

type IconStore struct {
	directory string
	write     sync.Mutex
	state     atomic.Pointer[iconSnapshot]
}

func OpenIcons(stateDir string) *IconStore {
	store := &IconStore{directory: filepath.Join(stateDir, iconDirectoryName)}
	loaded := &iconSnapshot{index: iconIndex{Version: 1}, preview: make(map[string]IconOverride)}
	defer store.state.Store(loaded)
	index, err := (library.Root{Path: store.directory}).ReadBounded(context.Background(), iconIndexName, 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return store
	}
	if err != nil {
		loaded.problem = err
		loaded.invalid = true
		return store
	}
	if err := json.Unmarshal(index, &loaded.index); err != nil || loaded.index.Version != 1 {
		loaded.problem = errors.New("invalid or unsupported custom icons index")
		loaded.invalid = true
		return store
	}
	seenRoles := make(map[string]bool)
	seenFiles := make(map[string]bool)
	for _, entry := range loaded.index.Overrides {
		if !isIconRole(entry.ID) || !library.ValidName(entry.File) || entry.File == iconIndexName ||
			seenRoles[entry.ID] || seenFiles[entry.File] {
			loaded.problem = errors.New("invalid custom icon record")
			loaded.invalid = true
			continue
		}
		seenRoles[entry.ID], seenFiles[entry.File] = true, true
		data, err := (library.Root{Path: store.directory}).ReadBounded(context.Background(), entry.File, media.IconByteLimit)
		if err != nil {
			loaded.problem = err
			continue
		}
		art, err := media.ParseIconArtwork(entry.File, data)
		if err != nil {
			loaded.problem = err
			continue
		}
		loaded.preview[entry.ID] = IconOverride{ID: entry.ID, SourceName: entry.SourceName, Artwork: art}
	}
	return store
}

func (s *IconStore) Lookup(id string) (IconOverride, bool) {
	if s == nil {
		return IconOverride{}, false
	}
	item, found := s.state.Load().preview[id]
	return item, found
}

func (s *IconStore) Snapshot() (IconSettings, error) {
	state := s.state.Load()
	result := IconSettings{Revision: strconv.FormatUint(state.index.Revision, 10), Overrides: []IconOverride{}}
	for _, group := range iconGroups {
		for _, role := range group.Roles {
			if icon, found := state.preview[role]; found {
				result.Overrides = append(result.Overrides, icon)
			}
		}
	}
	return result, state.problem
}

func (s *IconStore) Set(ctx context.Context, id, source string) (IconSettings, error) {
	if id == "" && source != "" || id != "" && !isIconRole(id) {
		return IconSettings{}, errors.New("invalid icon role")
	}
	var data []byte
	var entry storedIcon
	var art IconArtwork
	if source != "" {
		var err error
		data, art, err = readIconArtwork(ctx, source)
		if err != nil {
			return IconSettings{}, err
		}
		extension := strings.ToLower(filepath.Ext(source))
		entry = storedIcon{ID: id, SourceName: filepath.Base(source), File: rand.Text() + extension}
	}
	s.write.Lock()
	defer s.write.Unlock()
	old := s.state.Load()
	if err := ctx.Err(); err != nil {
		return IconSettings{}, err
	}
	if old.invalid {
		return IconSettings{}, old.problem
	}
	next := &iconSnapshot{index: iconIndex{Version: 1, Revision: old.index.Revision + 1}, preview: make(map[string]IconOverride)}
	var retired []string
	for _, item := range old.index.Overrides {
		if item.ID == id || id == "" {
			retired = append(retired, item.File)
		} else {
			next.index.Overrides = append(next.index.Overrides, item)
			if previous, ok := old.preview[item.ID]; ok {
				next.preview[item.ID] = previous
			} else {
				next.problem = old.problem
			}
		}
	}
	if err := os.MkdirAll(s.directory, 0o700); err != nil {
		return IconSettings{}, err
	}
	if source != "" {
		if err := library.ReplaceFileContext(ctx, filepath.Join(s.directory, entry.File), func(file *os.File) error {
			_, err := file.Write(data)
			return err
		}); err != nil {
			return IconSettings{}, err
		}
		next.index.Overrides = append(next.index.Overrides, entry)
		next.preview[id] = IconOverride{ID: id, SourceName: entry.SourceName, Artwork: art}
	}
	if err := library.ReplaceFileContext(ctx, filepath.Join(s.directory, iconIndexName), func(file *os.File) error {
		return json.NewEncoder(file).Encode(next.index)
	}); err != nil {
		if entry.File != "" {
			_ = os.Remove(filepath.Join(s.directory, entry.File))
		}
		return IconSettings{}, err
	}
	s.state.Store(next)
	for _, file := range retired {
		if library.ValidName(file) && file != iconIndexName {
			_ = os.Remove(filepath.Join(s.directory, file))
		}
	}
	result, _ := s.Snapshot()
	return result, nil
}

func ValidateIcon(ctx context.Context, source string) error {
	_, _, err := readIconArtwork(ctx, source)
	return err
}

func readIconArtwork(ctx context.Context, source string) ([]byte, IconArtwork, error) {
	if !filepath.IsAbs(source) || len(filepath.Base(source)) > 256 {
		return nil, IconArtwork{}, errors.New("choose an absolute icon file path")
	}
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, IconArtwork{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, IconArtwork{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, IconArtwork{}, errors.New("icon source must be a regular file")
	}
	data, err := (library.Root{Path: filepath.Dir(resolved)}).ReadBounded(ctx, filepath.Base(resolved), media.IconByteLimit)
	if err != nil {
		return nil, IconArtwork{}, err
	}
	art, err := media.ParseIconArtwork(source, data)
	if err != nil {
		return nil, IconArtwork{}, err
	}
	return data, art, ctx.Err()
}
