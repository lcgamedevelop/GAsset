package automation

import (
	"context"
	"errors"
	"strconv"

	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type commonThumbnailReply struct {
	Settings    thumbnails.CommonSettings `json:"settings"`
	Revision    string                    `json:"revision"`
	Unsupported []string                  `json:"unsupported_formats"`
}

func registerCommonThumbnailSettings(server *mcp.Server, options Options) {
	service := options.Thumbnails
	read := func() (commonThumbnailReply, error) {
		settings, revision, err := service.CommonSettings()
		return commonThumbnailReply{Settings: settings, Revision: strconv.FormatUint(revision, 10), Unsupported: []string{}}, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.thumbnail.common.settings", Description: "Read application-wide common thumbnail settings and unsupported formats."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, commonThumbnailReply, error) {
			result, err := read()
			return nil, result, err
		})
	if !options.Administration {
		return
	}
	save := func(ctx context.Context, expected string, settings thumbnails.CommonSettings) (commonThumbnailReply, error) {
		revision, err := strconv.ParseUint(expected, 10, 64)
		if err != nil {
			return commonThumbnailReply{}, errors.New("expected_revision must be a decimal revision")
		}
		if err := service.ConfigureCommon(ctx, settings, revision); err != nil {
			return commonThumbnailReply{}, err
		}
		if options.ThumbnailsChanged != nil {
			options.ThumbnailsChanged()
		}
		options.notifySettingsChange()
		return read()
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.thumbnail.common.set_settings", Description: "Save application-wide format switches, size mode, and source/decode limits."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
			Expected string                    `json:"expected_revision" jsonschema:"revision from thumbnail.common.settings"`
			Settings thumbnails.CommonSettings `json:"settings"`
		}) (*mcp.CallToolResult, commonThumbnailReply, error) {
			result, err := save(ctx, request.Expected, request.Settings)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.thumbnail.common.reset_settings", Description: "Restore the Common thumbnails plugin defaults."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
			Expected string `json:"expected_revision" jsonschema:"revision from thumbnail.common.settings"`
		}) (*mcp.CallToolResult, commonThumbnailReply, error) {
			result, err := save(ctx, request.Expected, thumbnails.DefaultCommonSettings())
			return nil, result, err
		})
}
