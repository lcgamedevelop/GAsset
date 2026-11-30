package plugins

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const ExplorerID = "gasset.explorer"
const ExplorerViewID = "gasset.explorer.files"

func explorerPackage() Package {
	headless := false
	return Package{Builtin: true, Enabled: true, Manifest: sdk.Manifest{
		ID: ExplorerID, Name: "Resource explorer", Version: "0.2.0", Protocol: sdk.ProtocolVersion,
		Index: 100, Scope: "Workspace", Stage: "Business", SharedWorkspaceRuntime: true, HeadlessSupport: &headless,
		SettingsSchemaID: "gasset.explorer.settings", SettingsSchemaVersion: 2,
		Views: []sdk.UIContribution{{ID: ExplorerViewID, Label: "Files", Kind: "files"}},
	}}
}

type packageRegistry struct {
	Version  int             `json:"version"`
	Revision string          `json:"revision,omitempty"`
	Packages []Package       `json:"packages"`
	Cleanup  []CleanupRecord `json:"cleanup,omitempty"`
}

func readPackageRegistry(data []byte) (packageRegistry, bool, error) {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
		var old []Package
		err := json.Unmarshal(data, &old)
		return packageRegistry{Version: 1, Packages: old}, true, err
	}
	var record packageRegistry
	if err := json.Unmarshal(data, &record); err != nil {
		return packageRegistry{}, false, err
	}
	if record.Version != 1 {
		return packageRegistry{}, false, errors.New("unsupported provider registry version")
	}
	return record, false, nil
}

// ExplorerGeneration identifies the active owner of the built-in Files view.
func (h *Host) ExplorerGeneration() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, pkg := range h.packages {
		if pkg.ID == ExplorerID && pkg.Builtin && pkg.Enabled {
			return pkg.Generation
		}
	}
	return ""
}
