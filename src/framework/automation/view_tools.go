package automation

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerViewTools(server *mcp.Server, views *library.ViewSessions, session *library.Session, files *library.Files) {
	type viewInput struct {
		ID string `json:"view_session_id"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.open", Description: "Open an independent logical view for this workspace."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, library.LogicalView, error) {
			view, err := views.Open()
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.state", Description: "Read a logical view. Views expire after 30 minutes of inactivity."},
		func(_ context.Context, _ *mcp.CallToolRequest, request viewInput) (*mcp.CallToolResult, library.LogicalView, error) {
			view, err := views.Read(request.ID)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.close", Description: "Release a logical view without closing the workspace."},
		func(_ context.Context, _ *mcp.CallToolRequest, request viewInput) (*mcp.CallToolResult, map[string]bool, error) {
			views.Close(request.ID)
			return nil, map[string]bool{"closed": true}, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.operation.get", Description: "Read the durable outcome of a mutation by its caller-supplied request ID."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
			ID string `json:"request_id"`
		}) (*mcp.CallToolResult, library.CommandReceipt, error) {
			outcome, err := session.CommandReceipt(ctx, request.ID)
			if err == nil {
				outcome = recoverPasteOutcome(ctx, session, files, outcome)
			}
			return nil, outcome, err
		})
}
