package library

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
)

const maxWorkspacePanes = 4

type WorkspacePaneLayout struct {
	Root    PaneLayoutNode `json:"root"`
	Focused string         `json:"focused"`
	NextID  uint64         `json:"nextId"`
}

type PaneLayoutNode struct {
	ID          string          `json:"id"`
	Direction   string          `json:"direction,omitempty"`
	Ratio       float32         `json:"ratio,omitempty"`
	First       *PaneLayoutNode `json:"first,omitempty"`
	Second      *PaneLayoutNode `json:"second,omitempty"`
	WorkspaceID string          `json:"workspaceId,omitempty"`
	View        ViewState       `json:"view,omitzero"`
}

// SavePaneLayout persists the complete Files tree for its owning workspace.
// A leaf can show another registered workspace and holds that workspace's place.
func (s *Workspaces) SavePaneLayout(id string, layout WorkspacePaneLayout) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validatePaneLayout(s.data, id, &layout); err != nil {
		return err
	}
	layout.Root = clonePaneNode(layout.Root)
	layout.normalizeOwner(id)
	if previous, exists := s.data.PaneLayouts[id]; exists && reflect.DeepEqual(previous, layout) {
		return nil
	}
	return s.changeLocked(func(data *Settings) error {
		data.PaneLayouts[id] = layout
		if leaf := paneForWorkspace(&layout.Root, id); leaf != nil {
			data.Views[id] = leaf.View
		}
		return nil
	})
}

func validatePaneLayout(data Settings, id string, layout *WorkspacePaneLayout) error {
	if findWorkspace(data.Workspaces, id) < 0 {
		return errors.New("pane layout owner is no longer registered")
	}
	seen := make(map[string]bool)
	leaves := 0
	focus := false
	var validate func(*PaneLayoutNode, int) bool
	validate = func(node *PaneLayoutNode, depth int) bool {
		if depth >= maxWorkspacePanes || len(node.ID) > 128 || !validStoredID(node.ID) || seen[node.ID] {
			return false
		}
		seen[node.ID] = true
		if node.First == nil && node.Second == nil {
			leaves++
			focus = focus || node.ID == layout.Focused
			owner := node.WorkspaceID
			if owner == "" {
				owner = id
			}
			index := findWorkspace(data.Workspaces, owner)
			return node.Direction == "" && node.Ratio == 0 && index >= 0 &&
				validPanePlace(data.Workspaces[index], node.View)
		}
		return node.First != nil && node.Second != nil && node.WorkspaceID == "" &&
			node.View == (ViewState{}) && (node.Direction == "right" || node.Direction == "down") &&
			node.Ratio > 0 && node.Ratio < 1 &&
			validate(node.First, depth+1) && validate(node.Second, depth+1)
	}
	if !validate(&layout.Root, 0) || leaves > maxWorkspacePanes || !focus {
		return errors.New("invalid workspace pane layout")
	}
	return nil
}

func (layout *WorkspacePaneLayout) normalizeOwner(id string) {
	visitPaneLeaves(&layout.Root, func(node *PaneLayoutNode) {
		if node.WorkspaceID == "" {
			node.WorkspaceID = id
		}
	})
}

func validPanePlace(workspace Workspace, view ViewState) bool {
	switch view.Mode {
	case "", "Details", "Grid", "Tree", "Columns":
	default:
		return false
	}
	if view.RootID == "" {
		return len(workspace.Roots) == 0 && (view.Directory == "" || view.Directory == ".")
	}
	if len(view.Directory) > 16384 || !fs.ValidPath(view.Directory) || strings.ContainsAny(view.Directory, "\\\x00") ||
		!filepath.IsLocal(filepath.FromSlash(view.Directory)) {
		return false
	}
	for _, root := range workspace.Roots {
		if root.ID == view.RootID {
			return true
		}
	}
	return false
}

func clonePaneNode(value PaneLayoutNode) PaneLayoutNode {
	if value.First != nil {
		first := clonePaneNode(*value.First)
		value.First = &first
	}
	if value.Second != nil {
		second := clonePaneNode(*value.Second)
		value.Second = &second
	}
	return value
}

func visitPaneLeaves(node *PaneLayoutNode, visit func(*PaneLayoutNode)) {
	if node.First == nil {
		visit(node)
		return
	}
	visitPaneLeaves(node.First, visit)
	visitPaneLeaves(node.Second, visit)
}

func paneForWorkspace(node *PaneLayoutNode, id string) *PaneLayoutNode {
	if node.First == nil {
		if node.WorkspaceID == id {
			return node
		}
		return nil
	}
	if first := paneForWorkspace(node.First, id); first != nil {
		return first
	}
	return paneForWorkspace(node.Second, id)
}

func (s *Settings) removePaneWorkspace(removed string) {
	delete(s.PaneLayouts, removed)
	for id, layout := range s.PaneLayouts {
		owner := s.Workspaces[findWorkspace(s.Workspaces, id)]
		defaultView := s.Views[id]
		if !validPanePlace(owner, defaultView) {
			defaultView = workspaceRootPlace(owner)
		}
		visitPaneLeaves(&layout.Root, func(leaf *PaneLayoutNode) {
			if leaf.WorkspaceID == removed {
				leaf.WorkspaceID, leaf.View = id, defaultView
			}
		})
		s.PaneLayouts[id] = layout
	}
}

func (s *Settings) updatePaneMount(workspace Workspace, rootID, path string, selectRoot, moved bool) {
	for owner, layout := range s.PaneLayouts {
		var selected *PaneLayoutNode
		if selectRoot && owner == workspace.ID {
			selected = paneForWorkspace(&layout.Root, workspace.ID)
		}
		visitPaneLeaves(&layout.Root, func(leaf *PaneLayoutNode) {
			if leaf.WorkspaceID != workspace.ID {
				return
			}
			place := &leaf.View
			switch {
			case selected == leaf:
				place.RootID, place.Directory = rootID, "."
			case place.RootID == "":
				place.RootID = workspaceRootPlace(workspace).RootID
				place.Directory = "."
			case place.RootID == rootID && moved:
				if path == "" {
					place.RootID = workspaceRootPlace(workspace).RootID
				}
				place.Directory = "."
			}
		})
		s.PaneLayouts[owner] = layout
	}
}

func workspaceRootPlace(workspace Workspace) ViewState {
	place := ViewState{Directory: "."}
	if len(workspace.Roots) > 0 {
		place.RootID = workspace.Roots[0].ID
	}
	return place
}
