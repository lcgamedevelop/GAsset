package library

import (
	"errors"
	"math"
)

// WorkspacePresentation stores the workspace's registered view type ID.
// SidebarWidth is retained to migrate a saved width from older profiles.
type WorkspacePresentation struct {
	SidebarWidth float32 `json:"sidebarWidth,omitempty"`
	FeatureType  string  `json:"featureType,omitempty"`
}

func (s *Workspaces) SavePresentation(id string, value WorkspacePresentation) error {
	if value.SidebarWidth < 0 || math.IsNaN(float64(value.SidebarWidth)) || math.IsInf(float64(value.SidebarWidth), 0) ||
		value.FeatureType != "" && !supportedWorkspaceFeature(value.FeatureType) {
		return errors.New("invalid workspace presentation")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if findWorkspace(s.data.Workspaces, id) < 0 {
		return errors.New("workspace is no longer registered")
	}
	if value == s.data.Presentations[id] {
		return nil
	}
	return s.changeLocked(func(settings *Settings) error {
		if value == (WorkspacePresentation{}) {
			delete(settings.Presentations, id)
		} else {
			settings.Presentations[id] = value
		}
		return nil
	})
}

func supportedWorkspaceFeature(id string) bool {
	switch id {
	case "gasset.explorer.files", "gasset.ui.preview.workspace", "gasset.diagram.class.workspace",
		"gasset.diagram.mindmap.workspace", "gasset.git.workspace":
		return true
	default:
		return false
	}
}
