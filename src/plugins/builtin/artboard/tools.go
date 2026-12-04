package artboard

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const toolPrefix = "gasset.ui.preview."

type readInput struct {
	ResourceID string `json:"resource_id" jsonschema:"indexed decimal asset ID"`
}

type validateInput struct {
	RootID string `json:"root_id" jsonschema:"mounted root ID of the canvas"`
	Text   string `json:"text" jsonschema:"complete preview 1 source"`
}

type replaceInput struct {
	ResourceID   string `json:"resource_id" jsonschema:"indexed asset ID as a decimal string"`
	FileRevision string `json:"file_revision" jsonschema:"revision returned by gasset.ui.preview.read"`
	Text         string `json:"text" jsonschema:"complete replacement preview 1 source"`
	RequestKey   string `json:"request_key" jsonschema:"stable key for retrying the same replacement"`
}

// RegisterTools exposes the canvas inventory and source commands in a workspace grant.
// The returned callback reconciles discovery with the installed provider generation.
func RegisterTools(server *mcp.Server, session *library.Session, files *library.Files, providers *plugins.Host, writes bool) func() {
	var registration sync.Mutex
	var registered string
	refresh := func() {
		registration.Lock()
		defer registration.Unlock()
		provider, enabled := providers.Binding(sdk.BindingArtboards)
		if !enabled || !provider.Builtin {
			if registered != "" {
				server.RemoveTools(toolPrefix+"list", toolPrefix+"read", toolPrefix+"export_layout", toolPrefix+"validate", toolPrefix+"replace")
				registered = ""
			}
			return
		}
		if registered == provider.Generation {
			return
		}
		registered = provider.Generation
		registerSourceTools(server, session, files, providers, writes, provider.Generation)
	}
	refresh()
	return refresh
}

func registerSourceTools(server *mcp.Server, session *library.Session, files *library.Files, providers *plugins.Host, writes bool, generation string) {
	available := func() error {
		provider, enabled := providers.Binding(sdk.BindingArtboards)
		if !enabled || provider.Generation != generation || !providers.ScopeAvailable(session.Scope()) {
			return errors.New("the UI Preview provider generation is no longer active")
		}
		return nil
	}
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "list", Description: "List UI Preview canvases by mounted root, directory and path."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input CanvasListInput) (*mcp.CallToolResult, CanvasPage, error) {
			if err := available(); err != nil {
				return nil, CanvasPage{}, err
			}
			result, err := ListCanvases(ctx, session, input)
			if err == nil {
				err = available()
			}
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "read", Description: "Read existing UI Preview source, screen dimensions and validation diagnostics."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input readInput) (*mcp.CallToolResult, EditSource, error) {
			if err := available(); err != nil {
				return nil, EditSource{}, err
			}
			id, err := parseResourceID(input.ResourceID)
			if err != nil {
				return nil, EditSource{}, err
			}
			result, err := ReadEditSource(ctx, session, id)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "export_layout", Description: "Read the canvas as versioned layout data with original asset references."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input readInput) (*mcp.CallToolResult, LayoutExport, error) {
			if err := available(); err != nil {
				return nil, LayoutExport{}, err
			}
			id, err := parseResourceID(input.ResourceID)
			if err != nil {
				return nil, LayoutExport{}, err
			}
			result, err := ExportLayout(ctx, session, id)
			if err == nil {
				err = available()
			}
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "validate", Description: "Validate preview 1 source and its workspace asset mount references."},
		func(_ context.Context, _ *mcp.CallToolRequest, input validateInput) (*mcp.CallToolResult, Validation, error) {
			if err := available(); err != nil {
				return nil, Validation{}, err
			}
			return nil, Validate(session.Workspace, input.RootID, input.Text), nil
		})
	if !writes {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "replace", Description: "Replace the exact UI Preview source revision in the current workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input replaceInput) (*mcp.CallToolResult, ReplaceResult, error) {
			id, err := parseResourceID(input.ResourceID)
			if err != nil {
				return nil, ReplaceResult{}, err
			}
			if input.RequestKey == "" || len(input.RequestKey) > 128 || input.FileRevision == "" {
				return nil, ReplaceResult{}, errors.New("a file revision and request key of 1 to 128 bytes are required")
			}
			if err := available(); err != nil {
				return nil, ReplaceResult{}, err
			}
			result, err := ReplaceEditSource(ctx, session, files, id, input.FileRevision, input.Text, input.RequestKey)
			if err != nil {
				if result.OperationID != "" {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, result, nil
				}
				return nil, ReplaceResult{}, err
			}
			return nil, result, nil
		})
}

func parseResourceID(text string) (int64, error) {
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != text {
		return 0, errors.New("expected an indexed decimal resource ID")
	}
	return id, nil
}
