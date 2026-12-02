package plugins

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func unityProjectRequired(id string) bool {
	switch id {
	case "unity-asset", "unity-meta", "unity-material", "unity-shader", "unity-shader-graph", "unity-shader-subgraph",
		"unity-animation", "unity-controller", "unity-override-controller", "unity-sprite-atlas":
		return true
	default:
		return false
	}
}

func (h *Host) WorkspaceClassifier(workspace library.Workspace) library.Classifier {
	var mu sync.Mutex
	var validUntil time.Time
	cache := make(map[UnityProject]bool)
	return func(source string) library.FileType {
		h.mu.RLock()
		packages := h.packages
		h.mu.RUnlock()
		return classify(packages, source, func() bool {
			h.unity.mu.RLock()
			detect := h.unity.settings.AutoDetect
			h.unity.mu.RUnlock()
			if !detect {
				return false
			}
			mu.Lock()
			defer mu.Unlock()
			if now := time.Now(); now.After(validUntil) || len(cache) > 4096 {
				clear(cache)
				validUntil = now.Add(750 * time.Millisecond)
			}
			return sourceUnityProject(workspace, cache, source)
		})
	}
}

func sourceUnityProject(workspace library.Workspace, cache map[UnityProject]bool, source string) bool {
	var selected library.Root
	var relative string
	for _, mount := range workspace.Roots {
		candidate, err := filepath.Rel(mount.Path, source)
		if err == nil && filepath.IsLocal(candidate) && len(mount.Path) > len(selected.Path) {
			selected, relative = mount, filepath.ToSlash(candidate)
		}
	}
	if selected.ID == "" {
		return false
	}
	directory := path.Dir(relative)
	var checked []UnityProject
	var root *os.Root
	defer func() {
		if root != nil {
			_ = root.Close()
		}
	}()
	found := false
	for {
		key := UnityProject{RootID: selected.ID, Directory: directory}
		if previous, ok := cache[key]; ok {
			found = previous
			break
		}
		checked = append(checked, key)
		if root == nil {
			var err error
			root, err = os.OpenRoot(selected.Path)
			if err != nil {
				break
			}
		}
		if probeUnityProject(root, directory) {
			found = true
			break
		}
		if directory == "." || strings.Count(directory, "/") > 128 {
			break
		}
		directory = path.Dir(directory)
	}
	for _, key := range checked {
		cache[key] = found
	}
	return found
}
