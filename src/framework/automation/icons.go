package automation

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerIcons(server *mcp.Server, options Options) {
	if options.Icons == nil {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.application.icons", Description: "Read application-wide icon overrides."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, preferences.IconSettings, error) {
			icons, err := options.Icons.Snapshot()
			return nil, icons, err
		})
	if !options.Administration {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.application.validate_icon", Description: "Validate a local SVG, PNG, or JPEG for icon import."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input struct {
			Path string `json:"path" jsonschema:"absolute path to an icon on this host"`
		}) (*mcp.CallToolResult, struct{}, error) {
			return nil, struct{}{}, preferences.ValidateIcon(ctx, input.Path)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.application.set_icon", Description: "Import an application icon or restore a default icon."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input struct {
			ID   string `json:"id" jsonschema:"icon role, or empty when restoring all roles"`
			Path string `json:"path,omitempty" jsonschema:"absolute local source path, or empty when restoring the default"`
		}) (*mcp.CallToolResult, preferences.IconSettings, error) {
			result, err := options.Icons.Set(ctx, input.ID, input.Path)
			if err == nil && options.IconsChanged != nil {
				options.IconsChanged()
			}
			if err == nil {
				options.notifySettingsChange()
			}
			return nil, result, err
		})
}
