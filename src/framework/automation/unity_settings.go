package automation

import (
	"context"
	"errors"
	"strconv"

	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type unitySettingsSnapshot struct {
	Settings plugins.UnitySettings `json:"settings"`
	Revision string                `json:"revision"`
}

func registerUnitySettings(server *mcp.Server, host *plugins.Host, options Options) {
	if host == nil || host.Unity() == nil {
		return
	}
	service := host.Unity()
	read := func() (unitySettingsSnapshot, error) {
		settings, revision, err := service.Settings()
		return unitySettingsSnapshot{settings, strconv.FormatUint(revision, 10)}, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.types.unity.settings", Description: "Read the application-wide Unity plugin settings."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, unitySettingsSnapshot, error) {
			state, err := read()
			return nil, state, err
		})
	if !options.Administration {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.types.unity.set_settings", Description: "Save Unity plugin settings with the expected revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
			Expected string                `json:"expected_revision"`
			Settings plugins.UnitySettings `json:"settings"`
		}) (*mcp.CallToolResult, unitySettingsSnapshot, error) {
			revision, err := strconv.ParseUint(in.Expected, 10, 64)
			if err != nil {
				return nil, unitySettingsSnapshot{}, errors.New("expected_revision must be a decimal revision")
			}
			if err := service.Configure(ctx, in.Settings, revision); err != nil {
				return nil, unitySettingsSnapshot{}, err
			}
			options.notifySettingsChange()
			state, err := read()
			return nil, state, err
		})
}
