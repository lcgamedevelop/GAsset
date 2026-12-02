package plugins

import (
	"slices"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Contribution struct {
	sdk.UIContribution
	Owner   sdk.OwnerRef
	Builtin bool
	Index   int
}

type Snapshot struct {
	Revision string
	Packages []Package
}

func (h *Host) Snapshot() Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return Snapshot{Revision: h.revision, Packages: clonePackages(h.packages)}
}

func (h *Host) Revision() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.revision
}

func (h *Host) Contributions() []Contribution {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return (Snapshot{Packages: h.packages}).Contributions()
}

func (s Snapshot) Contributions() []Contribution {
	var result []Contribution
	for _, provider := range s.Packages {
		if provider.Active() {
			for _, view := range provider.Views {
				view.TypeIDs = slices.Clone(view.TypeIDs)
				result = append(result, Contribution{UIContribution: view, Builtin: provider.Builtin, Index: provider.Index, Owner: sdk.OwnerRef{
					ProviderID: provider.ID, Generation: provider.Generation,
				}})
			}
		}
	}
	return result
}

func (h *Host) Binding(binding string) (Package, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, pkg := range h.packages {
		if pkg.Builtin && pkg.Active() && slices.Contains(pkg.Bindings, binding) {
			return pkg, true
		}
	}
	return Package{}, false
}

func (h *Host) ResourceType(providerID, typeID string) (sdk.ResourceType, Package, bool) {
	provider, ok := h.Find(providerID)
	if !ok {
		return sdk.ResourceType{}, Package{}, false
	}
	for _, kind := range provider.Types {
		if kind.ID == typeID {
			return kind, provider, true
		}
	}
	return sdk.ResourceType{}, Package{}, false
}

func (h *Host) CapabilityAction(providerID, typeID, capabilityID string) (string, bool) {
	capability, ok := h.ResourceCapability(providerID, typeID, capabilityID)
	return capability.Action, ok
}

func (h *Host) ResourceCapability(providerID, typeID, capabilityID string) (sdk.Capability, bool) {
	provider, ok := h.Find(providerID)
	if !ok {
		return sdk.Capability{}, false
	}
	for _, capability := range provider.Capabilities {
		if capability.ID == capabilityID && (len(capability.Types) == 0 || slices.Contains(capability.Types, typeID)) {
			return capability, true
		}
	}
	return sdk.Capability{}, false
}

func (h *Host) ScopeAvailable(scope string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return !h.closedScopes[scope] && h.ctx.Err() == nil
}
