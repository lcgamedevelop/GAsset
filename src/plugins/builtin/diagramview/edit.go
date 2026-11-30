package diagramview

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type replaceInput struct {
	Locator    documents.DiagramLocator `json:"locator"`
	Body       string                   `json:"body" jsonschema:"complete replacement Mermaid block of the same diagram kind"`
	RequestKey string                   `json:"request_key" jsonschema:"stable key for retrying this exact replacement"`
}

type replaceResult struct {
	Locator documents.DiagramLocator `json:"locator"`
	Receipt library.Receipt          `json:"receipt"`
}

func registerReplaceTool(server *mcp.Server, session *library.Session, prefix, kind string, options ToolOptions, available func() bool) {
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "replace", Description: "Replace one Mermaid diagram block at its exact source revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input replaceInput) (*mcp.CallToolResult, replaceResult, error) {
			result, err := replaceDiagram(ctx, session, kind, options, available, input)
			if err != nil && result.Receipt.OperationID != "" {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, result, nil
			}
			return nil, result, err
		})
}

func replaceDiagram(ctx context.Context, session *library.Session, kind string, options ToolOptions,
	available func() bool, input replaceInput) (replaceResult, error) {
	withdrawn := errors.New("the diagram provider generation is no longer active")
	authorize := func() error {
		if !available() {
			return withdrawn
		}
		return nil
	}
	if err := authorize(); err != nil {
		return replaceResult{}, err
	}
	id, err := parseDiagramResourceID(input.Locator.ResourceID)
	if err != nil {
		return replaceResult{}, err
	}
	replacement, err := documents.PrepareDiagramReplacement(input.Locator.BlockID, input.Body)
	if err != nil {
		return replaceResult{}, err
	}
	end, err := session.BeginWork()
	if err != nil {
		return replaceResult{}, err
	}
	defer end()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(session.Context, cancel)
	defer stop()
	fingerprint := sha256.Sum256([]byte("diagram-replace-v1\x00" + kind + "\x00" + input.Locator.BlockID + "\x00" + replacement.Body))
	snapshot, err := options.Files.TransformIndexedWorkspaceSource(ctx, session, id, input.Locator.FileRevision,
		fingerprint, documents.DiagramSourceLimit, input.RequestKey, authorize, func(_ library.Root, relative string, source []byte) ([]byte, error) {
			candidate, err := replacement.Apply(relative, kind, source)
			if err != nil {
				return nil, err
			}
			if _, err := options.Renderer.Render(ctx, rendering.Source{Kind: kind, Body: replacement.Body}, 128); err != nil {
				return nil, fmt.Errorf("could not validate the replacement Mermaid source: %w", err)
			}
			return candidate, nil
		})
	if snapshot.Receipt == nil {
		return replaceResult{}, err
	}
	locator := documents.DiagramLocator{ResourceID: input.Locator.ResourceID, BlockID: replacement.BlockID, FileRevision: snapshot.Revision}
	return replaceResult{Locator: locator, Receipt: *snapshot.Receipt}, err
}
