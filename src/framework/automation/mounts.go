package automation

import (
	"context"
	"errors"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mountRequest struct {
	Path   string `json:"path" jsonschema:"absolute path of a local directory"`
	RootID string `json:"root_id,omitempty" jsonschema:"stable ID of a mount to rebind"`
	Select bool   `json:"select,omitempty" jsonschema:"select the bound directory in Files"`
}

type unmountRequest struct {
	RootID string `json:"root_id" jsonschema:"stable ID of the mounted directory to unbind"`
}

func registerMounts(server *mcp.Server, change func(ctx context.Context, request library.MountChange) (library.MountReceipt, func(), error)) {
	apply := func(ctx context.Context, request library.MountChange) (*mcp.CallToolResult, library.MountReceipt, error) {
		complete, ok := ctx.Value(afterResponseKey{}).(*func())
		if !ok {
			return nil, library.MountReceipt{}, errors.New("mount change requires an active HTTP request")
		}
		receipt, finish, err := change(ctx, request)
		*complete = finish
		return nil, receipt, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.directory.mount", Description: "Mount or rebind a local folder in the granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request mountRequest) (*mcp.CallToolResult, library.MountReceipt, error) {
			if strings.TrimSpace(request.Path) == "" {
				return nil, library.MountReceipt{}, errors.New("select a folder")
			}
			return apply(ctx, library.MountChange{RootID: request.RootID, Path: request.Path, Select: request.Select})
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.directory.unmount", Description: "Unbind a root while retaining its registration and source files."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request unmountRequest) (*mcp.CallToolResult, library.MountReceipt, error) {
			return apply(ctx, library.MountChange{RootID: request.RootID})
		})
}
