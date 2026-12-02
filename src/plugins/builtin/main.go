package builtin

import (
	"context"
	"fmt"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/previewmedia"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func Run(id string) error {
	server := mcp.NewServer(&mcp.Implementation{Name: id, Version: "1.0.0"}, nil)
	switch id {
	case "class-diagrams", "mind-maps", "artboards", "image-thumbnails", "unity", "dcc":
		mcp.AddTool(server, &mcp.Tool{Name: "inspect", Description: "Read metadata for the selected asset."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request sdk.FileRequest) (*mcp.CallToolResult, sdk.Inspection, error) {
				result, err := inspect(ctx, id, request)
				return nil, result, err
			})
	case "production-media", sdk.FilesProviderID:
	default:
		return fmt.Errorf("unknown provider %q", id)
	}
	if id == "image-thumbnails" || id == "production-media" {
		mcp.AddTool(server, &mcp.Tool{Name: sdk.ThumbnailCapability, Description: "Render a bounded PNG into a host staging slot."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request sdk.ThumbnailRequest) (*mcp.CallToolResult, sdk.ThumbnailResult, error) {
				result, err := previewmedia.Render(ctx, request, id == "image-thumbnails")
				return nil, result, err
			})
	}
	if renderer := comparisonRenderer(id); renderer != "" {
		mcp.AddTool(server, &mcp.Tool{Name: sdk.ComparisonCapability, Description: "Choose the presentation for two captured resource versions."},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ sdk.ComparisonRequest) (*mcp.CallToolResult, sdk.ComparisonPresentation, error) {
				return nil, sdk.ComparisonPresentation{Renderer: renderer}, ctx.Err()
			})
	}
	return server.Run(context.Background(), &mcp.StdioTransport{MaxLineLength: sdk.FrameLimit})
}

func comparisonRenderer(id string) string {
	switch id {
	case "class-diagrams":
		return "class"
	case "artboards":
		return "uipreview"
	case "image-thumbnails":
		return "image"
	default:
		return ""
	}
}
