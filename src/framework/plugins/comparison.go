package plugins

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var ErrComparisonProvider = errors.New("the visual comparison provider is unavailable")

type ComparisonBinding struct {
	sdk.ComparisonPresentation
	Owner sdk.OwnerRef
}

// Comparison selects the active registration using each captured file's header.
// A valid side can identify the format of a missing or malformed counterpart.
func (h *Host) Comparison(ctx context.Context, scope string, input *sdk.ComparisonRequest, before, after []byte) (ComparisonBinding, error) {
	packages := h.Snapshot().Packages
	classify := func(path string, body []byte, items []Package) library.FileType {
		return classifyResource(items, path, nil, func() string { return documents.Header(bytes.NewReader(body)) })
	}
	oldType, newType := classify(input.Before.Path, before, packages), classify(input.After.Path, after, packages)
	input.Before.TypeID, input.After.TypeID = oldType.ID, newType.ID
	for _, kind := range []library.FileType{newType, oldType} {
		for _, provider := range packages {
			if !provider.Active() || provider.ID != kind.Provider {
				continue
			}
			action := comparisonAction(provider, kind.ID)
			if action == "" {
				continue
			}
			binding := ComparisonBinding{Owner: sdk.OwnerRef{ProviderID: provider.ID, Generation: provider.Generation, Scope: scope}}
			if err := h.CallOwned(ctx, binding.Owner, action, *input, &binding.ComparisonPresentation, false); err != nil {
				return binding, err
			}
			return binding, nil
		}
	}
	for _, provider := range packages {
		if provider.Active() {
			continue
		}
		provider.Enabled, provider.paused, provider.Problem = true, false, ""
		for _, kind := range []library.FileType{
			classify(input.After.Path, after, []Package{provider}),
			classify(input.Before.Path, before, []Package{provider}),
		} {
			if kind.Provider == provider.ID && comparisonAction(provider, kind.ID) != "" {
				return ComparisonBinding{}, ErrComparisonProvider
			}
		}
	}
	return ComparisonBinding{}, nil
}

func comparisonAction(provider Package, typeID string) string {
	for _, capability := range provider.Capabilities {
		if capability.ID == sdk.ComparisonCapability && (len(capability.Types) == 0 || slices.Contains(capability.Types, typeID)) {
			return capability.Action
		}
	}
	return ""
}
