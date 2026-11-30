package diagramview

import (
	"context"
	"errors"
	"path"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type createInput struct {
	RootID     string `json:"root_id" jsonschema:"ID of a mounted workspace root"`
	Path       string `json:"path" jsonschema:"mount-relative path of a new .mmd or .mermaid file"`
	Body       string `json:"body" jsonschema:"complete UTF-8 Mermaid source of the selected diagram kind"`
	RequestKey string `json:"request_key" jsonschema:"stable key of 1 to 128 bytes for retrying the exact creation"`
}

type createResult struct {
	RootID  string          `json:"root_id"`
	Path    string          `json:"path"`
	Receipt library.Receipt `json:"receipt"`
}

func registerCreateTool(server *mcp.Server, session *library.Session, prefix, kind string, options ToolOptions, available func() bool) {
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "create", Description: "Create a standalone diagram in a mounted workspace folder."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input createInput) (*mcp.CallToolResult, createResult, error) {
			result, err := createDiagram(ctx, session, kind, options, available, input)
			if err != nil && result.Receipt.OperationID != "" {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, result, nil
			}
			return nil, result, err
		})
}

func createDiagram(ctx context.Context, session *library.Session, kind string, options ToolOptions,
	available func() bool, input createInput) (createResult, error) {
	authorize := func() error {
		if !available() {
			return errors.New("the diagram provider generation is no longer active")
		}
		return nil
	}
	if err := authorize(); err != nil {
		return createResult{}, err
	}
	if !library.ValidTransferPath(input.Path) || !slices.Contains([]string{".mmd", ".mermaid", ".MMD", ".MERMAID"}, path.Ext(input.Path)) {
		return createResult{}, errors.New("expected a mount-relative Mermaid file")
	}
	if input.RootID == "" {
		return createResult{}, errors.New("a mounted root is required")
	}
	position := slices.IndexFunc(session.Workspace.Roots, func(root library.Root) bool {
		return root.ID == input.RootID && root.Path != ""
	})
	if position < 0 {
		return createResult{}, errors.New("the destination root is outside the workspace")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request := library.FileRequest{Action: library.Write, Session: session, DestinationRoot: session.Workspace.Roots[position],
		Directory: path.Dir(input.Path), Name: path.Base(input.Path), Contents: []byte(input.Body), RequestKey: input.RequestKey}
	receipt, err := options.Files.WriteValidatedText(ctx, request, "diagram-create-v1:"+kind, authorize, func(ctx context.Context) error {
		result, err := validateDiagram(ctx, options.Renderer, kind, input.Body)
		if err != nil || result.Valid {
			return err
		}
		for _, issue := range result.Diagnostics {
			if issue.Severity == "error" {
				return issue
			}
		}
		return errors.New("invalid Mermaid source")
	})
	return createResult{RootID: input.RootID, Path: input.Path, Receipt: receipt}, err
}
