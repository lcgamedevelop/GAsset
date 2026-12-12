package automation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pluginCommandInput struct {
	Data map[string]any `json:"data"`
}

func registerPluginCommands(server *mcp.Server, session *library.Session, host *plugins.Host, writes bool) func() {
	var registered []string
	refresh := func() {
		server.RemoveTools(registered...)
		registered = nil
		if host == nil {
			return
		}
		for _, provider := range host.Snapshot().Packages {
			if !provider.Active() {
				continue
			}
			owner := sdk.OwnerRef{ProviderID: provider.ID, Generation: provider.Generation, Scope: session.Scope()}
			for _, command := range provider.Commands {
				if command.Writes && !writes {
					continue
				}
				name := "gasset.plugin." + provider.ID + "." + command.ID
				registered = append(registered, name)
				mcp.AddTool(server, &mcp.Tool{Name: name, Description: "Run the registered plugin command in the granted workspace."},
					func(ctx context.Context, _ *mcp.CallToolRequest, input pluginCommandInput) (*mcp.CallToolResult, sdk.WorkspaceCommandResult, error) {
						var result sdk.WorkspaceCommandResult
						from, err := json.Marshal(input)
						if err != nil || len(from) > sdk.FrameLimit/2 {
							return nil, result, errors.New("plugin command input exceeds its frame budget")
						}
						done, err := session.BeginWork()
						if err != nil {
							return nil, result, err
						}
						defer done()
						ctx, cancel := context.WithCancel(ctx)
						defer cancel()
						stop := context.AfterFunc(session.Context, cancel)
						defer stop()
						err = host.CallOwned(ctx, owner, command.Action, sdk.WorkspaceCommandRequest{
							WorkspaceID: session.Workspace.ID, Data: input.Data,
						}, &result, command.Writes)
						return nil, result, err
					})
			}
		}
	}
	refresh()
	return refresh
}
