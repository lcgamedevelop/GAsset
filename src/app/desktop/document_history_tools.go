package desktop

import (
	"context"
	"errors"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type documentHistoryResult struct {
	Limit int                            `json:"limit"`
	Rows  []library.DocumentHistoryEntry `json:"rows"`
}

type documentHistoryOpen struct {
	ID int64 `json:"id" jsonschema:"record ID from history_list for this plugin and workspace"`
}

type documentHistoryConfigure struct {
	Limit    int    `json:"limit" jsonschema:"number of recent documents shown from 1 to 1000"`
	Revision uint64 `json:"revision" jsonschema:"revision from history_settings"`
}

type documentHistorySurface struct {
	Page string `json:"page"`
}

var documentHistoryTools = []string{
	"history_list", "history_open", "history_show", "browse_folders", "history_settings", "set_history_settings",
}

func (d *Desktop) registerDocumentHistoryTools(server *mcp.Server, session *library.Session, administration bool) func() {
	var registration sync.Mutex
	registered := make(map[string]string)
	refresh := func() {
		registration.Lock()
		defer registration.Unlock()
		for _, feature := range shellFeatures {
			document, supported := documents.HistoryProvider(feature.id)
			if !supported {
				continue
			}
			prefix := diagramKey(document.Kind, "")
			if document.Kind == "artboard" {
				prefix = artboardToolPrefix
			}
			_, provider, enabled := d.providers.ResourceType(document.Provider, document.Kind)
			if !enabled || !provider.Builtin {
				if registered[document.Provider] != "" {
					for _, suffix := range documentHistoryTools {
						server.RemoveTools(prefix + suffix)
					}
					delete(registered, document.Provider)
				}
				continue
			}
			if registered[document.Provider] != provider.Generation {
				registered[document.Provider] = provider.Generation
				d.addDocumentHistoryTools(server, session, document, provider.Generation, prefix, feature.title, administration)
			}
		}
	}
	refresh()
	return refresh
}

func (d *Desktop) addDocumentHistoryTools(server *mcp.Server, session *library.Session, document documents.HistoryDocument,
	generation, prefix, title string, administration bool) {
	check := func() error {
		if d.runtime.History == nil || !d.documentProviderCurrent(session, document, generation) {
			return library.ErrDocumentHistoryUnavailable
		}
		return nil
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "history_list", Description: "Read the latest successful opens in the granted workspace, including missing files."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, documentHistoryResult, error) {
			if err := check(); err != nil {
				return nil, documentHistoryResult{}, err
			}
			limit, rows, err := d.readDocumentHistory(ctx, session, document)
			if err == nil {
				err = check()
			}
			return nil, documentHistoryResult{Limit: limit, Rows: rows}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "history_open", Description: "Open a record from the active plugin history in the granted workspace. Use history_show to enter that page."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input documentHistoryOpen) (*mcp.CallToolResult, diagramPresentation, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(diagramPresentation, error)) {
				pane := d.browser()
				if !d.documentHistoryActive(pane, session, document, generation) {
					complete(diagramPresentation{}, library.ErrDocumentHistoryUnavailable)
					return
				}
				d.openDocumentHistory(ctx, pane, input.ID, complete)
			})
			return nil, result, err
		})
	navigate := func(ctx context.Context, folders bool) (documentHistorySurface, error) {
		return invokeDiagramView(ctx, d, session, func(complete func(documentHistorySurface, error)) {
			pane := d.browser()
			if err := check(); err != nil || d.closing || d.paneSession(pane) != session ||
				d.pluginUI.show || d.git.show || d.remote.active != "" || d.preview.full || d.preview.quick {
				complete(documentHistorySurface{}, library.ErrDocumentHistoryUnavailable)
				return
			}
			page, landing := "history", openFeatureHistory
			if folders {
				page, landing = "folders", openFeatureFolders
			}
			if !d.selectFeature(document.Provider, title, document.Kind, landing) {
				complete(documentHistorySurface{}, library.ErrDocumentHistoryUnavailable)
				return
			}
			complete(documentHistorySurface{Page: page}, nil)
		})
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "history_show", Description: "Show this plugin's recent documents in the active granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, documentHistorySurface, error) {
			result, err := navigate(ctx, false)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "browse_folders", Description: "Show this plugin's mounted folder browser in the active granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, documentHistorySurface, error) {
			result, err := navigate(ctx, true)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "history_settings", Description: "Read this plugin's application-wide history display limit and revision."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, documents.HistoryPreference, error) {
			if err := check(); err != nil {
				return nil, documents.HistoryPreference{}, err
			}
			result, err := d.runtime.History.Snapshot(document.Provider)
			return nil, result, err
		})
	if administration {
		mcp.AddTool(server, &mcp.Tool{Name: prefix + "set_history_settings", Description: "Set this plugin's history display limit using the current settings revision."},
			func(ctx context.Context, _ *mcp.CallToolRequest, input documentHistoryConfigure) (*mcp.CallToolResult, documents.HistoryPreference, error) {
				if err := check(); err != nil {
					return nil, documents.HistoryPreference{}, err
				}
				if input.Revision == 0 {
					return nil, documents.HistoryPreference{}, errors.New("a history settings revision is required")
				}
				result, err := d.configureDocumentHistory(ctx, document.Provider, input.Limit, input.Revision)
				return nil, result, err
			})
	}
}

func (d *Desktop) configureDocumentHistory(ctx context.Context, provider string, limit int, revision uint64) (documents.HistoryPreference, error) {
	result, err := d.runtime.History.Configure(ctx, provider, limit, revision)
	if err == nil {
		d.window.Update(func() {
			if !d.closing {
				d.refreshCurrentDocumentHistory(provider)
			}
		})
	}
	return result, err
}
