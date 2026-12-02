package unityproject

import (
	"context"
	"errors"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const listTool = "gasset.types.unity.projects"
const applyTool = "gasset.types.unity.apply_ignores"

func RegisterTools(server *mcp.Server, session *library.Session, host *plugins.Host, writes bool) func() {
	var mu sync.Mutex
	var generation string
	refresh := func() {
		mu.Lock()
		defer mu.Unlock()
		provider, enabled := host.Binding(sdk.BindingUnity)
		if !enabled || !provider.Builtin {
			if generation != "" {
				server.RemoveTools(listTool, applyTool)
				generation = ""
			}
			return
		}
		if generation == provider.Generation {
			return
		}
		generation = provider.Generation
		current := func() bool {
			active, ok := host.Binding(sdk.BindingUnity)
			return ok && active.Builtin && provider.Generation == active.Generation
		}
		mcp.AddTool(server, &mcp.Tool{Name: listTool, Description: "List Unity projects in the selected workspace."},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, plugins.UnityProjects, error) {
				if !current() {
					return nil, plugins.UnityProjects{}, errors.New("Unity provider changed")
				}
				value, err := host.Unity().Projects(ctx, session)
				return nil, value, err
			})
		if writes {
			mcp.AddTool(server, &mcp.Tool{Name: applyTool, Description: "Add missing ignore defaults to a verified Unity project in this workspace."},
				func(ctx context.Context, _ *mcp.CallToolRequest, project plugins.UnityProject) (*mcp.CallToolResult, plugins.UnityApply, error) {
					if !current() {
						return nil, plugins.UnityApply{}, errors.New("Unity provider changed")
					}
					value, err := host.Unity().ApplyIgnores(ctx, session, project)
					return nil, value, err
				})
		}
	}
	refresh()
	return refresh
}
