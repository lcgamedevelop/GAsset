package automation

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DesktopUpdateStatus reports the local application's update operation.
type DesktopUpdateStatus struct {
	Enabled          bool   `json:"enabled"`
	CurrentVersion   string `json:"current_version"`
	AvailableVersion string `json:"available_version,omitempty"`
	Phase            string `json:"phase"`
	Notes            string `json:"notes,omitempty"`
	Downloaded       int64  `json:"downloaded,omitempty"`
	Total            int64  `json:"total,omitempty"`
	Error            string `json:"error,omitempty"`
}

type DesktopUpdater interface {
	UpdateStatus(context.Context) (DesktopUpdateStatus, error)
	CheckForUpdates(context.Context) (DesktopUpdateStatus, error)
	PrepareUpdateInstall(context.Context, string) (DesktopUpdateStatus, func(), error)
}

func registerDesktopUpdates(server *mcp.Server, options Options) {
	updater := options.DesktopUpdater
	if updater == nil || !options.Administration {
		return
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "gasset.framework.application.update_status", Description: "Read the desktop version, available update, and operation progress.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, DesktopUpdateStatus, error) {
		status, err := updater.UpdateStatus(ctx)
		return nil, status, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "gasset.framework.application.check_for_updates", Description: "Start checking the desktop application's signed release feed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, DesktopUpdateStatus, error) {
		status, err := updater.CheckForUpdates(ctx)
		return nil, status, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "gasset.framework.application.install_update", Description: "Install the checked version and restart the desktop after saving its state.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
		Version string `json:"version"`
	}) (*mcp.CallToolResult, DesktopUpdateStatus, error) {
		complete, ok := ctx.Value(afterResponseKey{}).(*func())
		if !ok {
			return nil, DesktopUpdateStatus{}, errors.New("installing an application update requires an active HTTP request")
		}
		status, start, err := updater.PrepareUpdateInstall(ctx, request.Version)
		if err == nil {
			*complete = start
		}
		return nil, status, err
	})
}
