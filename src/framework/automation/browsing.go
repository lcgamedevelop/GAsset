package automation

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AssetRequest struct {
	ID int64 `json:"id" jsonschema:"asset ID from list_assets"`
}

type FolderPathRequest struct {
	Root   string `json:"root,omitempty" jsonschema:"mounted root ID when path is relative"`
	Path   string `json:"path" jsonschema:"absolute or mount-relative directory path"`
	Hidden bool   `json:"hidden,omitempty" jsonschema:"include hidden and ignored directories on local hosts"`
}

type BrowseRequest struct {
	Root       string            `json:"root" jsonschema:"mounted root ID"`
	Directory  string            `json:"directory,omitempty" jsonschema:"directory relative to the mount"`
	Hidden     bool              `json:"hidden,omitempty" jsonschema:"include dot names and ignored entries"`
	Search     string            `json:"search,omitempty"`
	Types      []string          `json:"types,omitempty" jsonschema:"file type IDs from list_assets; matching folders remain visible"`
	Extensions []string          `json:"extensions,omitempty" jsonschema:"up to 64 exact suffixes with leading dots, or an empty string for no extension"`
	Sort       *library.SortSpec `json:"sort,omitempty"`
	Offset     int               `json:"offset,omitempty"`
	Limit      int               `json:"limit,omitempty"`
}

type BrowseResult struct {
	Entries []library.Entry      `json:"entries"`
	Totals  library.BrowseTotals `json:"totals"`
	Matched int64                `json:"matched"`
	More    bool                 `json:"more"`
}

func registerBrowsing(server *mcp.Server, session *library.Session, providers *plugins.Host, options Options, writes bool) {
	if options.Remote == nil && session.Catalog != nil {
		mcp.AddTool(server, &mcp.Tool{Name: "browse_files", Description: "Read a local mounted directory with optional hidden and ignored entries."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request BrowseRequest) (*mcp.CallToolResult, BrowseResult, error) {
				if !hasRoot(session.Workspace, request.Root) || request.Offset < 0 || request.Limit < 0 || request.Limit > 100 ||
					len(request.Search) > 4096 || len(request.Directory) > 16384 || len(request.Types) > 128 {
					return nil, BrowseResult{}, errors.New("invalid mounted directory query")
				}
				limit := request.Limit
				if limit == 0 {
					limit = 100
				}
				query := library.Query{RootID: request.Root, Directory: request.Directory, Search: request.Search,
					Hidden: request.Hidden, Types: request.Types, KeepFolders: true, Offset: request.Offset, Limit: limit + 1}
				if err := query.SetExtensionFilters(request.Extensions); err != nil {
					return nil, BrowseResult{}, err
				}
				if request.Sort != nil {
					query.Sort = *request.Sort
				}
				page, err := session.BrowsePage(ctx, query)
				if err != nil {
					return nil, BrowseResult{}, err
				}
				if page.Entries == nil {
					page.Entries = []library.Entry{}
				}
				return nil, BrowseResult{Entries: page.Entries[:min(len(page.Entries), limit)],
					Totals: page.Totals, Matched: page.Matched, More: len(page.Entries) > limit}, nil
			})
		if providers != nil {
			type extensionRequest struct {
				Search string `json:"search,omitempty" jsonschema:"case-sensitive extension substring"`
			}
			mcp.AddTool(server, &mcp.Tool{Name: "list_file_extensions", Description: "List registered and indexed file extensions in the granted workspace."},
				func(ctx context.Context, _ *mcp.CallToolRequest, request extensionRequest) (*mcp.CallToolResult, plugins.FileExtensionOptions, error) {
					result, err := providers.FileExtensionOptions(ctx, session, library.Query{}, request.Search, nil)
					return nil, result, err
				})
		}
	}
	mcp.AddTool(server, &mcp.Tool{Name: "resolve_folder", Description: "Resolve an existing directory in the granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request FolderPathRequest) (*mcp.CallToolResult, library.MountedFolder, error) {
			if request.Hidden && options.Remote != nil {
				return nil, library.MountedFolder{}, errors.New("permission_denied")
			}
			folder, err := session.ResolveBrowseFolder(ctx, request.Root, request.Path, request.Hidden)
			return nil, folder, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "suggest_folders", Description: "Suggest up to five folder paths in the granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request FolderPathRequest) (*mcp.CallToolResult, []library.MountedFolder, error) {
			if request.Hidden && options.Remote != nil {
				return nil, nil, errors.New("permission_denied")
			}
			folders, err := session.BrowseFolderSuggestions(ctx, request.Root, request.Path, request.Hidden)
			return nil, folders, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "inspect_asset", Description: "Read current metadata and recursive folder totals."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request AssetRequest) (*mcp.CallToolResult, library.Entry, error) {
			entry, err := session.Catalog.Find(ctx, request.ID)
			return nil, entry, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "calculate_folder_size", Description: "Queue a scoped folder reconciliation and recursive size calculation."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request AssetRequest) (*mcp.CallToolResult, library.FolderSummary, error) {
			entry, err := session.Catalog.Find(ctx, request.ID)
			if err != nil {
				return nil, library.FolderSummary{}, err
			}
			if !entry.Directory {
				return nil, library.FolderSummary{}, errors.New("select a folder")
			}
			session.CalculateFolder(entry.RootID, entry.Relative)
			return nil, library.FolderSummary{State: library.FolderPending}, nil
		})
	registerThumbnails(server, session, options)
	registerCache(server, session, options, writes)
}
