package automation

import (
	"context"
	"errors"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ProviderInfo struct {
	Manifest       sdk.Manifest `json:"manifest"`
	Enabled        bool         `json:"enabled"`
	Bundled        bool         `json:"bundled"`
	Generation     string       `json:"generation"`
	InstallationID string       `json:"installation_id,omitempty"`
}

type ProviderRequest struct {
	ID         string `json:"id"`
	Generation string `json:"generation"`
}

type ProviderToggle struct {
	ID         string `json:"id"`
	Generation string `json:"generation"`
	Enabled    bool   `json:"enabled"`
}

type ProviderDetails struct {
	Providers       []ProviderInfo          `json:"providers"`
	CatalogRevision string                  `json:"catalog_revision"`
	PendingCleanup  []plugins.CleanupRecord `json:"pending_cleanup,omitempty"`
	Restorable      []sdk.Manifest          `json:"restorable,omitempty"`
}

type ProviderCatalog struct {
	Revision            string                 `json:"revision"`
	Views               []plugins.Contribution `json:"views"`
	ComparisonProviders []ProviderRequest      `json:"comparison_providers,omitempty"`
}

func registerProviderCatalog(server *mcp.Server, providers *plugins.Host) {
	if providers == nil {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.catalog", Description: "Read the active provider catalog for this host."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ProviderCatalog, error) {
			snapshot := providers.Snapshot()
			views := snapshot.Contributions()
			if views == nil {
				views = []plugins.Contribution{}
			}
			catalog := ProviderCatalog{Revision: snapshot.Revision, Views: views}
			for _, provider := range snapshot.Packages {
				if provider.Enabled && slices.ContainsFunc(provider.Capabilities, func(capability sdk.Capability) bool {
					return capability.ID == sdk.ComparisonCapability
				}) {
					catalog.ComparisonProviders = append(catalog.ComparisonProviders, ProviderRequest{ID: provider.ID, Generation: provider.Generation})
				}
			}
			return nil, catalog, nil
		})
}

func registerProviders(server *mcp.Server, providers *plugins.Host, options Options) {
	if providers == nil {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "provider_details", Description: "Read installed provider contracts and generations."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ProviderDetails, error) {
			snapshot := providers.Snapshot()
			result := ProviderDetails{Providers: []ProviderInfo{}, CatalogRevision: snapshot.Revision}
			if options.Administration {
				result.PendingCleanup = providers.PendingCleanup()
				for _, bundle := range providers.RestorableBundles() {
					manifest := bundle.Manifest
					manifest.Executables = nil
					result.Restorable = append(result.Restorable, manifest)
				}
			}
			for _, provider := range snapshot.Packages {
				manifest := provider.Manifest
				manifest.Executables = map[string]string{}
				result.Providers = append(result.Providers, ProviderInfo{Manifest: manifest, Enabled: provider.Enabled,
					Bundled: provider.Builtin, Generation: provider.Generation, InstallationID: provider.InstallationID})
			}
			return nil, result, nil
		})
	if !options.Administration {
		return
	}
	changed := func() {
		if options.ProvidersChanged != nil {
			options.ProvidersChanged()
		}
	}
	mcp.AddTool(server, &mcp.Tool{Name: "set_provider_enabled", Description: "Enable or disable the expected provider generation."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request ProviderToggle) (*mcp.CallToolResult, map[string]bool, error) {
			err := providers.SetEnabledExpected(request.ID, request.Generation, request.Enabled)
			if err == nil {
				changed()
			}
			return nil, map[string]bool{"updated": err == nil}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "remove_provider", Description: "Remove the expected provider generation while preserving source data."},
		func(_ context.Context, _ *mcp.CallToolRequest, request ProviderRequest) (*mcp.CallToolResult, plugins.Removal, error) {
			if request.Generation == "" {
				return nil, plugins.Removal{}, errors.New("provider generation is required")
			}
			result, err := providers.RemoveExpected(request.ID, request.Generation)
			if result.Removed {
				changed()
			}
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "retry_provider_cleanup", Description: "Retry cleanup of a retired provider installation."},
		func(_ context.Context, _ *mcp.CallToolRequest, request plugins.CleanupRecord) (*mcp.CallToolResult, map[string]bool, error) {
			if request.ProviderID == "" || request.InstallationID == "" {
				return nil, nil, errors.New("provider ID and installation ID are required")
			}
			err := providers.RetryCleanup(request.ProviderID, request.InstallationID)
			return nil, map[string]bool{"cleaned": err == nil}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "install_provider", Description: "Validate and install an explicitly selected ZIP archive."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
			Archive string `json:"archive"`
		}) (*mcp.CallToolResult, map[string]bool, error) {
			candidate, err := providers.PrepareInstall(request.Archive)
			if err == nil {
				err = providers.Install(request.Archive, candidate)
			}
			if err == nil {
				changed()
			}
			return nil, map[string]bool{"installed": err == nil}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "restore_bundled_provider", Description: "Explicitly reinstall a removed bundled provider."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
			ID string `json:"id"`
		}) (*mcp.CallToolResult, map[string]bool, error) {
			err := providers.RestoreBundled(request.ID)
			if err == nil {
				changed()
			}
			return nil, map[string]bool{"installed": err == nil}, err
		})
}
