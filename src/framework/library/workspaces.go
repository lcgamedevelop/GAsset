package library

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

const settingsVersion = 1
const workspaceSettingsFile = "workspaces.json"

type Root struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

func (r Root) Label() string {
	if r.Name != "" {
		return r.Name
	}
	return filepath.Base(r.Path)
}

type Workspace struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Roots         []Root         `json:"roots"`
	DetachedRoots []DetachedRoot `json:"detachedRoots,omitempty"`
}

type ViewState struct {
	RootID    string `json:"rootId"`
	Directory string `json:"directory"`
	Mode      string `json:"mode"`
}

type Settings struct {
	Version       int                              `json:"version"`
	Sort          SortSpec                         `json:"sort"`
	Active        string                           `json:"active"`
	Workspaces    []Workspace                      `json:"workspaces"`
	Views         map[string]ViewState             `json:"views"`
	PaneLayouts   map[string]WorkspacePaneLayout   `json:"paneLayouts,omitempty"`
	Presentations map[string]WorkspacePresentation `json:"presentations,omitempty"`
}

type Workspaces struct {
	mu          sync.Mutex
	path        string
	data        Settings
	sortVersion atomic.Uint64
}

func OpenWorkspaces(stateDir string) (*Workspaces, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	store := &Workspaces{
		path: filepath.Join(stateDir, workspaceSettingsFile),
		data: Settings{Version: settingsVersion, Sort: DefaultSort(), Views: make(map[string]ViewState), PaneLayouts: make(map[string]WorkspacePaneLayout), Presentations: make(map[string]WorkspacePresentation)},
	}
	data, err := os.ReadFile(store.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return store, nil
	case err != nil:
		return nil, err
	}
	var settings Settings
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, fmt.Errorf("read workspace settings: %w", err)
	}
	if settings.Version != settingsVersion {
		return nil, fmt.Errorf("unsupported workspace settings version %d", settings.Version)
	}
	settings.Sort = settings.Sort.Normalized()
	if err := settings.Sort.Validate(); err != nil {
		return nil, err
	}
	for id, layout := range settings.PaneLayouts {
		if err := validatePaneLayout(settings, id, &layout); err != nil {
			return nil, fmt.Errorf("read file pane layout for %q: %w", id, err)
		}
		layout.normalizeOwner(id)
		settings.PaneLayouts[id] = layout
	}
	store.data = cloneSettings(settings)
	return store, nil
}

func (s *Workspaces) Snapshot() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.data)
}

func (s *Workspaces) Lookup(id string) (Workspace, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := findWorkspace(s.data.Workspaces, id)
	if index < 0 {
		return Workspace{}, false
	}
	workspace := s.data.Workspaces[index]
	workspace.Roots = slices.Clone(workspace.Roots)
	workspace.DetachedRoots = slices.Clone(workspace.DetachedRoots)
	return workspace, true
}

func (s *Workspaces) Add(name string, directories []string) (Workspace, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Workspace{}, errors.New("enter a workspace name")
	}
	if len(directories) == 0 {
		return Workspace{}, errors.New("choose a workspace folder")
	}
	workspace := Workspace{ID: rand.Text(), Name: name}
	for _, directory := range directories {
		root, err := openFolder(directory)
		if err != nil {
			return Workspace{}, err
		}
		if slices.ContainsFunc(workspace.Roots, func(registered Root) bool {
			previous, err := os.Stat(registered.Path)
			return err == nil && os.SameFile(previous, root.info)
		}) {
			continue
		}
		workspace.Roots = append(workspace.Roots, root.Root)
	}
	err := s.change(func(data *Settings) error {
		data.Workspaces = append(data.Workspaces, workspace)
		data.Active = workspace.ID
		return nil
	})
	return workspace, err
}

func (s *Workspaces) Select(id string) error {
	return s.change(func(data *Settings) error {
		if findWorkspace(data.Workspaces, id) < 0 {
			return errors.New("workspace is no longer registered")
		}
		data.Active = id
		return nil
	})
}

func (s *Workspaces) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("enter a workspace name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := findWorkspace(s.data.Workspaces, id)
	if index < 0 {
		return errors.New("workspace is no longer registered")
	}
	if s.data.Workspaces[index].Name == name {
		return nil
	}
	return s.changeLocked(func(data *Settings) error {
		data.Workspaces[index].Name = name
		return nil
	})
}

func (s *Workspaces) Deactivate(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || s.data.Active != id {
		return nil
	}
	return s.changeLocked(func(data *Settings) error {
		data.Active = ""
		return nil
	})
}

func (s *Workspaces) Remove(id string) error {
	return s.change(func(data *Settings) error {
		index := findWorkspace(data.Workspaces, id)
		if index < 0 {
			return errors.New("workspace is no longer registered")
		}
		data.Workspaces = slices.Delete(data.Workspaces, index, index+1)
		delete(data.Views, id)
		delete(data.Presentations, id)
		data.removePaneWorkspace(id)
		if data.Active == id {
			data.Active = ""
			if len(data.Workspaces) > 0 {
				data.Active = data.Workspaces[0].ID
			}
		}
		return nil
	})
}

func (s *Workspaces) SaveView(id string, view ViewState) error {
	return s.change(func(data *Settings) error {
		index := findWorkspace(data.Workspaces, id)
		if index < 0 {
			return errors.New("workspace is no longer registered")
		}
		if !slices.ContainsFunc(data.Workspaces[index].Roots, func(root Root) bool {
			return root.ID == view.RootID
		}) {
			return errors.New("folder is outside the workspace")
		}
		data.Views[id] = view
		if layout, exists := data.PaneLayouts[id]; exists {
			if leaf := paneForWorkspace(&layout.Root, id); leaf != nil {
				if !validPanePlace(data.Workspaces[index], view) {
					return errors.New("invalid workspace pane location")
				}
				leaf.View = view
				data.PaneLayouts[id] = layout
			}
		}
		return nil
	})
}

func (s *Workspaces) SaveSort(spec SortSpec) error {
	version, err := s.ReserveSort(spec)
	if err != nil {
		return err
	}
	return s.CommitSort(version, spec)
}

func (s *Workspaces) SetFoldersFirst(enabled bool) error {
	version := s.sortVersion.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != s.sortVersion.Load() {
		return nil
	}
	return s.changeLocked(func(data *Settings) error {
		data.Sort.FoldersFirst = enabled
		return nil
	})
}

func (s *Workspaces) ReserveSort(spec SortSpec) (uint64, error) {
	if err := spec.Validate(); err != nil {
		return 0, err
	}
	return s.sortVersion.Add(1), nil
}

func (s *Workspaces) SortVersion() uint64 { return s.sortVersion.Load() }

func (s *Workspaces) CommitSort(version uint64, spec SortSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != s.sortVersion.Load() {
		return nil
	}
	return s.changeLocked(func(data *Settings) error {
		data.Sort = spec
		return nil
	})
}

func (s *Workspaces) change(update func(*Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeLocked(update)
}

func (s *Workspaces) changeLocked(update func(*Settings) error) error {
	next := cloneSettings(s.data)
	if err := update(&next); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := ReplaceFile(s.path, func(file *os.File) error {
		_, err := file.Write(data)
		return err
	}); err != nil {
		return err
	}
	s.data = next
	return nil
}

func cloneSettings(data Settings) Settings {
	next := data
	next.Workspaces = slices.Clone(data.Workspaces)
	for index := range next.Workspaces {
		next.Workspaces[index].Roots = slices.Clone(next.Workspaces[index].Roots)
		next.Workspaces[index].DetachedRoots = slices.Clone(next.Workspaces[index].DetachedRoots)
	}
	next.Views = make(map[string]ViewState, len(data.Views))
	for id, view := range data.Views {
		next.Views[id] = view
	}
	next.Presentations = make(map[string]WorkspacePresentation, len(data.Presentations))
	maps.Copy(next.Presentations, data.Presentations)
	next.PaneLayouts = make(map[string]WorkspacePaneLayout, len(data.PaneLayouts))
	for id, layout := range data.PaneLayouts {
		layout.Root = clonePaneNode(layout.Root)
		next.PaneLayouts[id] = layout
	}
	return next
}

func findWorkspace(workspaces []Workspace, id string) int {
	return slices.IndexFunc(workspaces, func(workspace Workspace) bool {
		return workspace.ID == id
	})
}

type folder struct {
	Root
	info fs.FileInfo
}

func openFolder(directory string) (folder, error) {
	if strings.TrimSpace(directory) == "" {
		return folder{}, errors.New("select a folder")
	}
	absolute, err := filepath.Abs(strings.TrimSpace(directory))
	if err != nil {
		return folder{}, err
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return folder{}, fmt.Errorf("open workspace folder: %w", err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return folder{}, err
	}
	if !info.IsDir() {
		return folder{}, errors.New("select a folder")
	}
	return folder{Root: Root{ID: rand.Text(), Path: canonical}, info: info}, nil
}
