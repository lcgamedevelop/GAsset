package automation

import (
	"context"
	"errors"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerExplorerTools(server *mcp.Server, scope fileViewScope, views *library.ViewSessions, files *library.Files,
	host *plugins.Host, options Options, writes bool) func() {
	if host == nil {
		return func() {}
	}
	var mu sync.Mutex
	var generation string
	refresh := func() {
		mu.Lock()
		defer mu.Unlock()
		active := host.ExplorerGeneration()
		if generation == active {
			return
		}
		if generation != "" {
			server.RemoveTools("get_sort", "set_sort", "file_clipboard", viewClipboardTool, pastePreviewTool, pasteConfirmTool, pasteCancelTool)
		}
		generation = active
		if active == "" {
			return
		}
		authorize := func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if host.ExplorerGeneration() != active {
				return errors.New("Resource explorer generation changed")
			}
			return nil
		}
		if options.Settings != nil {
			registerExplorerSort(server, authorize, options, writes)
		}
		if writes && files != nil && scope.session.Catalog != nil {
			registerFileViewClipboard(server, views, files, scope, active, authorize)
		}
		if writes && options.Settings != nil && options.Remote == nil && options.FileClipboard != nil {
			registerFileClipboard(server, scope.session, active, authorize, options)
		}
	}
	refresh()
	return refresh
}

func registerExplorerSort(server *mcp.Server, authorize func(context.Context) error, options Options, writes bool) {
	mcp.AddTool(server, &mcp.Tool{Name: "get_sort", Description: "Read the Resource explorer sort preference shared by file views."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, library.SortSpec, error) {
			if err := authorize(ctx); err != nil {
				return nil, library.SortSpec{}, err
			}
			return nil, options.Settings.Snapshot().Sort, nil
		})
	if writes {
		mcp.AddTool(server, &mcp.Tool{Name: "set_sort", Description: "Save the Resource explorer sort preference shared by file views."},
			func(ctx context.Context, _ *mcp.CallToolRequest, spec library.SortSpec) (*mcp.CallToolResult, library.SortSpec, error) {
				if err := authorize(ctx); err != nil {
					return nil, library.SortSpec{}, err
				}
				if err := options.Settings.SaveSort(spec); err != nil {
					return nil, library.SortSpec{}, err
				}
				current := options.Settings.Snapshot().Sort
				if options.SortChanged != nil {
					options.SortChanged(current)
				}
				return nil, current, nil
			})
	}
}
