package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

const maxWorkspaceRoots = 128

type DetachedRoot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type MountChange struct {
	RootID string
	Path   string
	Select bool
}

type MountReceipt struct {
	RootID  string `json:"root_id"`
	Changed bool   `json:"changed"`
}

// ChangeMount commits folder bindings and related view state together. The caller
// supplies the session snapshot so a retired scope cannot mutate a new binding.
func (s *Workspaces) ChangeMount(ctx context.Context, expected Workspace, request MountChange) (MountReceipt, error) {
	if err := ctx.Err(); err != nil {
		return MountReceipt{}, err
	}
	if len(request.Path) > 16384 || request.Path != "" && !filepath.IsAbs(request.Path) ||
		request.RootID != "" && !ValidName(request.RootID) {
		return MountReceipt{}, errors.New("invalid workspace mount request")
	}
	var target folder
	if request.Path != "" {
		var err error
		target, err = openFolder(request.Path)
		if err != nil {
			return MountReceipt{}, err
		}
	} else if request.RootID == "" {
		return MountReceipt{}, errors.New("select a mount to unbind")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return MountReceipt{}, err
	}
	index := findWorkspace(s.data.Workspaces, expected.ID)
	if index < 0 || !slices.Equal(s.data.Workspaces[index].Roots, expected.Roots) ||
		!slices.Equal(s.data.Workspaces[index].DetachedRoots, expected.DetachedRoots) {
		return MountReceipt{}, errors.New("workspace mount scope changed")
	}
	var result MountReceipt
	unchanged := errors.New("workspace mount unchanged")
	err := s.changeLocked(func(settings *Settings) error {
		workspace := &settings.Workspaces[index]
		id, changed, err := workspace.changeMount(request, target)
		if err != nil {
			return err
		}
		result = MountReceipt{RootID: id, Changed: changed}
		view, exists := settings.Views[expected.ID]
		if request.Path != "" && (request.Select || view.RootID == "" && len(expected.Roots) == 0) {
			if view.RootID != id || view.Directory != "." {
				view.RootID, view.Directory = id, "."
				settings.Views[expected.ID] = view
				result.Changed = true
			}
		} else if exists && view.RootID == id && changed {
			if request.Path != "" {
				view.Directory = "."
			} else if len(workspace.Roots) > 0 {
				view.RootID, view.Directory = workspace.Roots[0].ID, "."
			} else {
				view.RootID, view.Directory = "", "."
			}
			settings.Views[expected.ID] = view
		}
		if !result.Changed {
			return unchanged
		}
		settings.updatePaneMount(*workspace, id, request.Path, request.Select, changed)
		return nil
	})
	if err == unchanged {
		return result, nil
	}
	if err != nil {
		return MountReceipt{}, err
	}
	return result, nil
}

func (w *Workspace) changeMount(request MountChange, target folder) (string, bool, error) {
	active := slices.IndexFunc(w.Roots, func(root Root) bool { return root.ID == request.RootID })
	detached := slices.IndexFunc(w.DetachedRoots, func(root DetachedRoot) bool { return root.ID == request.RootID })
	if request.RootID != "" && active < 0 && detached < 0 {
		return "", false, errors.New("mount is no longer registered")
	}
	if request.Path == "" {
		if active < 0 {
			return request.RootID, false, nil
		}
		root := w.Roots[active]
		w.DetachedRoots = append(w.DetachedRoots, DetachedRoot{ID: root.ID, Name: root.Label()})
		w.Roots = slices.Delete(w.Roots, active, active+1)
		return root.ID, true, nil
	}
	for _, root := range w.Roots {
		info, err := os.Stat(root.Path)
		if root.Path != target.Path && (err != nil || !os.SameFile(info, target.info)) {
			continue
		}
		if request.RootID != "" && request.RootID != root.ID {
			return "", false, errors.New("folder is already bound to another mount")
		}
		if root.Path == target.Path || request.RootID == "" {
			return root.ID, false, nil
		}
	}
	if request.RootID != "" {
		target.ID = request.RootID
	} else if len(w.Roots)+len(w.DetachedRoots) >= maxWorkspaceRoots {
		return "", false, errors.New("workspace mount limit exceeded")
	}
	if active >= 0 {
		target.Name = w.Roots[active].Label()
		w.Roots[active] = target.Root
	} else {
		if detached >= 0 {
			target.Name = w.DetachedRoots[detached].Name
			w.DetachedRoots = slices.Delete(w.DetachedRoots, detached, detached+1)
		}
		w.Roots = append(w.Roots, target.Root)
	}
	return target.ID, true, nil
}
