package diagramview

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listInput struct {
	ResourceID string `json:"resource_id" jsonschema:"indexed decimal asset ID or verified imported UUID of a Markdown file"`
}

type readInput struct {
	Locator documents.DiagramLocator `json:"locator"`
}

type blockEntry struct {
	Locator documents.DiagramLocator `json:"locator"`
	Title   string                   `json:"title"`
	Path    string                   `json:"path"`
	RootID  string                   `json:"root_id"`
	Line    int                      `json:"line"`
}

type listResult struct {
	Items []blockEntry `json:"items"`
}

type collectionResult struct {
	Items  []blockEntry `json:"items"`
	Cursor string       `json:"cursor"`
}

type readResult struct {
	Locator documents.DiagramLocator `json:"locator"`
	Body    string                   `json:"body"`
	Path    string                   `json:"path"`
	Line    int                      `json:"line"`
}

// ToolOptions grants edits through the workspace file service and shared renderer.
// A read-only workspace uses the zero value.
type ToolOptions struct {
	Files    *library.Files
	Renderer *rendering.Renderer
}

// RegisterTools reconciles the workspace source tools as their providers become available.
func RegisterTools(server *mcp.Server, session *library.Session, providers *plugins.Host, options ToolOptions) func() {
	type binding struct{ key, kind, generation string }
	bindings := []binding{{key: sdk.BindingClassDiagrams, kind: "class"}, {key: sdk.BindingMindMaps, kind: "mindmap"}}
	var registration sync.Mutex
	refresh := func() {
		registration.Lock()
		defer registration.Unlock()
		for i := range bindings {
			bound := &bindings[i]
			prefix := "gasset.diagram." + bound.kind + "."
			provider, enabled := providers.Binding(bound.key)
			if !enabled || !provider.Builtin {
				if bound.generation != "" {
					server.RemoveTools(prefix+"list", prefix+"read", prefix+"list_blocks", prefix+"read_block",
						prefix+"validate", prefix+"create", prefix+"replace")
					bound.generation = ""
				}
				continue
			}
			if provider.Generation == bound.generation {
				continue
			}
			bound.generation = provider.Generation
			registerSourceTools(server, session, providers, provider, prefix, bound.kind, options)
		}
	}
	refresh()
	return refresh
}

func registerSourceTools(server *mcp.Server, session *library.Session, providers *plugins.Host,
	provider plugins.Package, prefix, kind string, options ToolOptions) {
	available := func() bool {
		current, enabled := providers.Find(provider.ID)
		return enabled && current.Builtin && current.Generation == provider.Generation &&
			session.Context.Err() == nil && providers.ScopeAvailable(session.Scope())
	}
	withdrawn := errors.New("the diagram provider generation is no longer active")
	readSource := func(ctx context.Context, id, revision string, markdownOnly bool) (documents.MarkdownDiagrams, library.Entry, error) {
		if !available() {
			return documents.MarkdownDiagrams{}, library.Entry{}, withdrawn
		}
		end, err := session.BeginWork()
		if err != nil {
			return documents.MarkdownDiagrams{}, library.Entry{}, err
		}
		defer end()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(session.Context, cancel)
		defer stop()
		source, entry, err := readIndexedSource(ctx, session, id, kind, revision, markdownOnly)
		if err == nil && !available() {
			err = withdrawn
		}
		return source, entry, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "list", Description: "List standalone and fenced diagrams by mounted root, directory, title or path."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input CollectionQuery) (*mcp.CallToolResult, collectionResult, error) {
			if !available() {
				return nil, collectionResult{}, withdrawn
			}
			if input.Limit == 0 {
				input.Limit = 24
			}
			page, err := queryCollection(ctx, session, kind, input, true)
			if err != nil {
				return nil, collectionResult{}, err
			}
			if !available() {
				return nil, collectionResult{}, withdrawn
			}
			items := make([]blockEntry, 0, len(page.Items))
			for _, item := range page.Items {
				items = append(items, blockEntry{Locator: item.Locator, Title: item.Title, Path: item.Entry.Relative, RootID: item.Entry.RootID, Line: item.Line})
			}
			return nil, collectionResult{Items: items, Cursor: page.Cursor}, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "list_blocks", Description: "List this diagram kind's fenced blocks in one indexed Markdown file."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, listResult, error) {
			source, entry, err := readSource(ctx, input.ResourceID, "", true)
			if err != nil {
				return nil, listResult{}, err
			}
			items := make([]blockEntry, 0, len(source.Blocks))
			for _, block := range source.Blocks {
				locator := documents.DiagramLocator{ResourceID: strconv.FormatInt(entry.ID, 10), BlockID: block.ID, FileRevision: source.Revision}
				items = append(items, blockEntry{Locator: locator, Title: block.Title, Path: entry.Relative, RootID: entry.RootID, Line: block.Line})
			}
			return nil, listResult{Items: items}, nil
		})
	bindRead := func(name, description string, markdownOnly bool) {
		mcp.AddTool(server, &mcp.Tool{Name: prefix + name, Description: description},
			func(ctx context.Context, _ *mcp.CallToolRequest, input readInput) (*mcp.CallToolResult, readResult, error) {
				locator := input.Locator
				if len(locator.FileRevision) != 64 || len(locator.BlockID) == 0 || len(locator.BlockID) > 64 {
					return nil, readResult{}, errors.New("expected a diagram block ID and its exact file revision")
				}
				source, entry, err := readSource(ctx, locator.ResourceID, locator.FileRevision, markdownOnly)
				if err != nil {
					return nil, readResult{}, err
				}
				index := slices.IndexFunc(source.Blocks, func(block documents.MarkdownDiagram) bool { return block.ID == locator.BlockID })
				if index < 0 {
					return nil, readResult{}, errors.New("the diagram block is unavailable for this provider")
				}
				block := source.Blocks[index]
				locator.ResourceID = strconv.FormatInt(entry.ID, 10)
				locator.FileRevision = source.Revision
				return nil, readResult{Locator: locator, Body: block.Body, Path: entry.Relative, Line: block.Line}, nil
			})
	}
	bindRead("read", "Read a standalone or fenced Mermaid block at its exact indexed source revision.", false)
	bindRead("read_block", "Read a fenced Mermaid block at the exact indexed Markdown source revision.", true)
	if options.Renderer != nil {
		registerValidateTool(server, session, prefix, kind, options, available)
	}
	if options.Files != nil && options.Renderer != nil {
		registerCreateTool(server, session, prefix, kind, options, available)
		registerReplaceTool(server, session, prefix, kind, options, available)
	}
}

func readIndexedSource(ctx context.Context, session *library.Session, resourceID, kind, revision string,
	markdownOnly bool) (documents.MarkdownDiagrams, library.Entry, error) {
	if err := session.Context.Err(); err != nil {
		return documents.MarkdownDiagrams{}, library.Entry{}, err
	}
	id, err := parseDiagramResourceID(resourceID)
	if err != nil {
		return documents.MarkdownDiagrams{}, library.Entry{}, err
	}
	entry, err := session.Catalog.Find(ctx, id)
	if err != nil {
		return documents.MarkdownDiagrams{}, library.Entry{}, err
	}
	read := documents.ReadDiagramSource
	if markdownOnly {
		read = documents.ReadMarkdownDiagrams
	}
	for _, root := range session.Workspace.Roots {
		if root.ID == entry.RootID {
			source, err := read(ctx, root, entry, kind, revision)
			return source, entry, err
		}
	}
	return documents.MarkdownDiagrams{}, library.Entry{}, errors.New("the diagram source root is outside the workspace")
}

func parseDiagramResourceID(resourceID string) (int64, error) {
	id, err := strconv.ParseInt(resourceID, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != resourceID {
		return 0, errors.New("expected an indexed decimal resource ID")
	}
	return id, nil
}
