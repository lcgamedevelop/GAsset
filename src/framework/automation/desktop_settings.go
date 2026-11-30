package automation

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type desktopSettingsResult struct {
	Values    preferences.Desktop `json:"values"`
	Defaults  preferences.Desktop `json:"defaults"`
	Shortcuts shortcuts.Snapshot  `json:"shortcuts"`
}

func applicationSettingsResult(value preferences.Desktop) desktopSettingsResult {
	return desktopSettingsResult{Values: value, Defaults: preferences.DefaultDesktop(), Shortcuts: value.Shortcuts.Snapshot()}
}

func registerDesktopSettings(server *mcp.Server, options Options) {
	store := options.DesktopSettings
	if store == nil || !options.Administration {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.application.settings", Description: "Read desktop settings and defaults, including effective and default shortcuts for each action."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, desktopSettingsResult, error) {
			value, err := store.Snapshot()
			return nil, applicationSettingsResult(value), err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.application.configure_settings", Description: "Save desktop settings and shortcut overrides and apply them to the running desktop. Omitted values are kept. Conflicting shortcuts reject the update."},
		func(ctx context.Context, _ *mcp.CallToolRequest, patch preferences.DesktopPatch) (*mcp.CallToolResult, desktopSettingsResult, error) {
			value, err := store.Configure(ctx, patch)
			return nil, applicationSettingsResult(value), err
		})
}

func (options Options) notifySettingsChange() {
	if options.SettingsChanged != nil {
		options.SettingsChanged()
	}
}
