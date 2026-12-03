package worker

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Asset struct {
	Root     *os.Root
	File     *os.File
	Relative string
}

type Actions struct {
	Inspect    func(context.Context, Asset) (sdk.Inspection, error)
	Thumbnail  func(context.Context, sdk.ThumbnailRequest) (sdk.ThumbnailResult, error)
	Comparison string
}

// Serve starts one package's SDK server on its inherited stdio transport.
func Serve(id string, actions Actions) {
	server := mcp.NewServer(&mcp.Implementation{Name: id, Version: "1.0.0"}, nil)
	if actions.Inspect != nil {
		mcp.AddTool(server, &mcp.Tool{Name: "inspect", Description: "Read metadata for the selected asset."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request sdk.FileRequest) (*mcp.CallToolResult, sdk.Inspection, error) {
				result, err := inspect(ctx, request, actions.Inspect)
				return nil, result, err
			})
	}
	if actions.Thumbnail != nil {
		mcp.AddTool(server, &mcp.Tool{Name: sdk.ThumbnailCapability, Description: "Render a bounded PNG into a host staging slot."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request sdk.ThumbnailRequest) (*mcp.CallToolResult, sdk.ThumbnailResult, error) {
				result, err := actions.Thumbnail(ctx, request)
				return nil, result, err
			})
	}
	if actions.Comparison != "" {
		mcp.AddTool(server, &mcp.Tool{Name: sdk.ComparisonCapability, Description: "Choose the presentation for two captured resource versions."},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ sdk.ComparisonRequest) (*mcp.CallToolResult, sdk.ComparisonPresentation, error) {
				return nil, sdk.ComparisonPresentation{Renderer: actions.Comparison}, ctx.Err()
			})
	}
	if err := server.Run(context.Background(), &mcp.StdioTransport{MaxLineLength: sdk.FrameLimit}); err != nil {
		log.Fatal(err)
	}
}

func inspect(ctx context.Context, request sdk.FileRequest, handler func(context.Context, Asset) (sdk.Inspection, error)) (sdk.Inspection, error) {
	if err := ctx.Err(); err != nil {
		return sdk.Inspection{}, err
	}
	relative, err := filepath.Rel(request.Root, request.Path)
	if err != nil || !filepath.IsLocal(relative) {
		return sdk.Inspection{}, errors.New("asset is outside the mounted root")
	}
	root, err := os.OpenRoot(request.Root)
	if err != nil {
		return sdk.Inspection{}, err
	}
	defer root.Close()
	file, err := (library.Root{Path: request.Root}).OpenRegularFile(filepath.ToSlash(relative))
	if err != nil {
		return sdk.Inspection{}, err
	}
	defer file.Close()
	return handler(ctx, Asset{Root: root, File: file, Relative: relative})
}

func (asset Asset) SidecarPreview() *sdk.PreviewSource {
	for _, candidate := range []string{asset.Relative + ".preview.png", asset.Relative + ".preview.jpg"} {
		if info, err := asset.Root.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return &sdk.PreviewSource{Kind: "image", Path: filepath.ToSlash(candidate)}
		}
	}
	return nil
}
