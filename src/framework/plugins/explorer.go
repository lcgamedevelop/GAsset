package plugins

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const ExplorerID = sdk.FilesProviderID
const ExplorerViewID = sdk.FilesViewID
const registryVersion = 2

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
	if record.Version != 1 && record.Version != registryVersion {
		return packageRegistry{}, false, errors.New("unsupported provider registry version")
	}
	return record, false, nil
}

// ExplorerGeneration identifies the active owner of the built-in Files view.
func (h *Host) ExplorerGeneration() string {
	pkg, _ := h.Binding(sdk.BindingFiles)
	return pkg.Generation
}
