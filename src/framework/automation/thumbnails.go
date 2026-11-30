package automation

import (
	"context"
	"encoding/base64"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ThumbnailRequest struct {
	ID     int64 `json:"id"`
	Bounds int   `json:"bounds"`
}

type ThumbnailResult struct {
	Key   string `json:"key"`
	Bytes int    `json:"bytes"`
}

type ArtifactRequest struct {
	Key    string `json:"key"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type ArtifactChunk struct {
	Data string `json:"data" jsonschema:"base64 encoded PNG bytes"`
	End  bool   `json:"end"`
}

func registerThumbnails(server *mcp.Server, session *library.Session, options Options) {
	if options.Thumbnails == nil {
		return
	}
	registerCommonThumbnailSettings(server, options)
	type providerQuery struct {
		Extension string `json:"extension" jsonschema:"file extension with an optional leading dot"`
	}
	type providerResult struct {
		Providers []thumbnails.Provider `json:"providers"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "gasset.framework.resource.thumbnail_providers",
		Description: "List active thumbnail providers for a file extension in this workspace.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, query providerQuery) (*mcp.CallToolResult, providerResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, providerResult{}, err
		}
		providers, err := options.Thumbnails.Providers(query.Extension)
		return nil, providerResult{Providers: providers}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "request_thumbnail", Description: "Generate or reuse a bounded content thumbnail for an indexed asset."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request ThumbnailRequest) (*mcp.CallToolResult, ThumbnailResult, error) {
			entry, err := session.Catalog.Find(ctx, request.ID)
			if err != nil {
				return nil, ThumbnailResult{}, err
			}
			artifact, err := options.Thumbnails.Get(ctx, session, entry, request.Bounds)
			if err == nil && len(artifact.PNG) == 0 {
				err = errors.New("asset has no content thumbnail")
			}
			return nil, ThumbnailResult{Key: artifact.Key, Bytes: len(artifact.PNG)}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "read_thumbnail", Description: "Read a scoped thumbnail artifact in bounded byte chunks."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request ArtifactRequest) (*mcp.CallToolResult, ArtifactChunk, error) {
			data, end, err := options.Thumbnails.Read(ctx, session.Scope(), request.Key, request.Offset, request.Limit)
			return nil, ArtifactChunk{Data: base64.StdEncoding.EncodeToString(data), End: end}, err
		})
}
