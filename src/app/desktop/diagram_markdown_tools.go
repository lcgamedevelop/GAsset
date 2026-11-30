package desktop

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type diagramResourceInput struct {
	ResourceID      string `json:"resource_id" jsonschema:"decimal asset ID of an indexed diagram source"`
	ContentRevision string `json:"content_revision,omitempty" jsonschema:"optional file revision from list or list_blocks"`
}

type diagramBlockInput struct {
	Locator documents.DiagramLocator `json:"locator" jsonschema:"block locator from list or list_blocks"`
}

func (d *Desktop) registerDiagramViewTools(server *mcp.Server, session *library.Session, providers *plugins.Host, writes bool) func() {
	var registration sync.Mutex
	registered := make(map[string]string)
	refresh := func() {
		registration.Lock()
		defer registration.Unlock()
		for _, diagram := range diagramKinds {
			resourceTool := diagramKey(diagram.kind, "open_resource")
			blockTool := diagramKey(diagram.kind, "open")
			viewTools := []string{resourceTool, blockTool, diagramKey(diagram.kind, "navigate_target"),
				diagramKey(diagram.kind, "source"), diagramKey(diagram.kind, "back"), diagramKey(diagram.kind, "viewport"),
				diagramKey(diagram.kind, "export_image"), diagramKey(diagram.kind, "export_svg")}
			for _, suffix := range diagramBrowserToolSuffixes {
				viewTools = append(viewTools, diagramKey(diagram.kind, suffix))
			}
			_, provider, enabled := providers.ResourceType(diagram.provider, diagram.kind)
			if !enabled || !provider.Builtin {
				if registered[diagram.kind] != "" {
					server.RemoveTools(viewTools...)
					delete(registered, diagram.kind)
				}
				continue
			}
			if registered[diagram.kind] == provider.Generation {
				continue
			}
			registered[diagram.kind] = provider.Generation
			open := func(ctx context.Context, locator documents.DiagramLocator) (*mcp.CallToolResult, diagramPresentation, error) {
				result, err := d.openDiagramFromMCP(ctx, session, provider.ID, provider.Generation, diagram.kind, locator)
				return nil, result, err
			}
			mcp.AddTool(server, &mcp.Tool{Name: resourceTool, Description: "Open a diagram source or its block chooser in the desktop."},
				func(ctx context.Context, _ *mcp.CallToolRequest, input diagramResourceInput) (*mcp.CallToolResult, diagramPresentation, error) {
					return open(ctx, documents.DiagramLocator{ResourceID: input.ResourceID, FileRevision: input.ContentRevision})
				})
			mcp.AddTool(server, &mcp.Tool{Name: blockTool, Description: "Open the selected diagram block in the desktop."},
				func(ctx context.Context, _ *mcp.CallToolRequest, input diagramBlockInput) (*mcp.CallToolResult, diagramPresentation, error) {
					if input.Locator.BlockID == "" || input.Locator.FileRevision == "" {
						return nil, diagramPresentation{}, errors.New("a block ID and source revision are required")
					}
					return open(ctx, input.Locator)
				})
			d.registerDiagramNavigationTools(server, session, provider.ID, provider.Generation, diagram.kind)
			d.registerDiagramViewportTool(server, session, provider.ID, provider.Generation, diagram.kind)
			d.registerDiagramExportTool(server, session, provider.ID, provider.Generation, diagram.kind, writes)
			d.registerDiagramBrowserTools(server, session, provider.ID, provider.Generation, diagram.kind)
		}
	}
	refresh()
	return refresh
}

// activeDiagramView is called on the UI thread to check the current viewer's owner and scope.
func (d *Desktop) activeDiagramView(session *library.Session, provider, generation, kind string) bool {
	preview := &d.preview
	if d.closing || !preview.full || preview.renderer != "mermaid" || preview.session != session || preview.pane == nil ||
		preview.pane != d.browser() || d.pluginUI.show || d.git.show || d.remote.active != "" ||
		preview.diagramKind() != kind || session.Context.Err() != nil {
		return false
	}
	owner := sdk.OwnerRef{ProviderID: provider, Generation: generation, Scope: session.Scope()}
	current, enabled := d.providers.Find(provider)
	return preview.owner == owner && enabled && current.Builtin && current.Generation == generation && d.providers.ScopeAvailable(owner.Scope)
}

func (d *Desktop) openDiagramFromMCP(ctx context.Context, session *library.Session, provider, generation,
	kind string, locator documents.DiagramLocator) (diagramPresentation, error) {
	id, err := strconv.ParseInt(locator.ResourceID, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != locator.ResourceID {
		return diagramPresentation{}, errors.New("expected an indexed decimal resource ID")
	}
	entry, err := session.Catalog.Find(ctx, id)
	if err != nil {
		return diagramPresentation{}, err
	}
	type response struct {
		result diagramPresentation
		err    error
	}
	reply := make(chan response, 1)
	d.window.Update(func() {
		if err := ctx.Err(); err != nil {
			reply <- response{err: err}
			return
		}
		pane := d.browser()
		current, enabled := d.providers.Find(provider)
		if d.closing || d.paneSession(pane) != session || (pane.kind != "" && pane.kind != kind) || d.pluginUI.show || d.git.show ||
			d.remote.active != "" || !enabled || generation != current.Generation || !d.providers.ScopeAvailable(session.Scope()) {
			reply <- response{err: errors.New("opening a diagram requires Files or the matching diagram page in the granted workspace")}
			return
		}
		var origin *diagramOrigin
		if view := pane.diagrams[kind]; pane.browsingDocuments && view != nil && pane.kind == kind {
			location := view.location
			for index, item := range location.items {
				if item.Entry.ID == entry.ID && (location.query == "" || item.Locator.BlockID == locator.BlockID) {
					origin = &diagramOrigin{browser: view, location: location, key: location.key(index)}
					break
				}
			}
		}
		d.openDiagramSource(ctx, pane, entry, provider, kind, locator.FileRevision, locator.BlockID, origin,
			func(result diagramPresentation, err error) { reply <- response{result, err} })
	})
	select {
	case result := <-reply:
		return result.result, result.err
	case <-session.Context.Done():
		return diagramPresentation{}, session.Context.Err()
	case <-ctx.Done():
		return diagramPresentation{}, ctx.Err()
	}
}
