package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type diagramViewInput struct {
	Event string `json:"event,omitempty"`
	Value string `json:"value,omitempty"`
}

type diagramNavigateInput struct {
	diagramViewInput
	Direction string  `json:"direction"`
	ViewID    *string `json:"view_id,omitempty"`
}

type diagramNavigateResult struct {
	Changed     bool   `json:"changed"`
	ResourceID  string `json:"resource_id"`
	BlockID     string `json:"block_id"`
	CanPrevious bool   `json:"can_previous"`
	CanNext     bool   `json:"can_next"`
}

type diagramSourceInput struct {
	diagramViewInput
	Visible *bool `json:"visible,omitempty" jsonschema:"source visibility, or omit to toggle"`
}

type diagramSourceResult struct {
	Visible bool `json:"visible"`
}

var errInactiveDiagramView = errors.New("the matching diagram viewer is not active in the granted workspace")

func (d *Desktop) registerDiagramNavigationTools(server *mcp.Server, session *library.Session,
	provider, generation, kind string) {
	active := func() bool { return d.activeDiagramView(session, provider, generation, kind) }
	mcp.AddTool(server,
		&mcp.Tool{
			Name:        diagramKey(kind, "navigate_target"),
			Description: "Open the previous or next diagram in the current directory, search, or block order.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"properties":{
					"direction":{"enum":["previous","next"]},
					"view_id":{"type":"string","description":"Optional ID of the current viewer"},
					"event":{"type":"string"},
					"value":{"type":"string"}
				},
				"required":["direction"],
				"additionalProperties":false
			}`),
		},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramNavigateInput) (*mcp.CallToolResult, diagramNavigateResult, error) {
			direction := 1
			if input.Direction == "previous" {
				direction = -1
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(diagramNavigateResult, error)) {
				if !active() {
					complete(diagramNavigateResult{}, errInactiveDiagramView)
					return
				}
				revision := d.preview.revision
				if input.ViewID != nil && *input.ViewID != revision {
					complete(d.diagramNavigationState(false), nil)
					return
				}
				current := func() bool { return active() && d.preview.revision == revision }
				d.navigateDiagramTarget(ctx, direction, current, func(changed bool, err error) {
					if err != nil {
						complete(diagramNavigateResult{}, err)
						return
					}
					complete(d.diagramNavigationState(changed), nil)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server,
		&mcp.Tool{Name: diagramKey(kind, "source"), Description: "Show, hide or toggle the current diagram source."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramSourceInput) (*mcp.CallToolResult, diagramSourceResult, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(diagramSourceResult, error)) {
				if !active() || d.preview.body == "" {
					complete(diagramSourceResult{}, errInactiveDiagramView)
					return
				}
				complete(diagramSourceResult{Visible: d.setDiagramSourceVisible(input.Visible)}, nil)
			})
			return nil, result, err
		})
	mcp.AddTool(server,
		&mcp.Tool{Name: diagramKey(kind, "back"), Description: "Return one step from the diagram, block chooser, or directory."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ diagramViewInput) (*mcp.CallToolResult, diagramPresentation, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(diagramPresentation, error)) {
				if !d.backDiagramFromMCP(session, provider, generation, kind, active) {
					complete(diagramPresentation{}, errInactiveDiagramView)
					return
				}
				complete(diagramPresentation{Presentation: "pane"}, nil)
			})
			return nil, result, err
		})
}

func (d *Desktop) diagramNavigationState(changed bool) diagramNavigateResult {
	resource, block := d.diagramViewTarget()
	return diagramNavigateResult{
		Changed: changed, ResourceID: resource, BlockID: block,
		CanPrevious: d.diagramNeighbor(-1) >= 0,
		CanNext:     d.diagramNeighbor(1) >= 0 || d.canPageDiagramTarget(1),
	}
}

func (d *Desktop) diagramViewTarget() (resource, block string) {
	if d.preview.entry.ID > 0 {
		resource = strconv.FormatInt(d.preview.entry.ID, 10)
	}
	if view := d.preview.markdown; view != nil && view.index >= 0 && view.index < len(view.document.Blocks) {
		block = view.document.Blocks[view.index].ID
	} else if d.preview.markdown == nil && d.preview.body != "" {
		block = documents.StandaloneDiagramBlockID(d.preview.body)
	}
	return resource, block
}

func (d *Desktop) backDiagramFromMCP(session *library.Session, provider, generation, kind string, active func() bool) bool {
	if active() {
		d.diagramBack()
		return true
	}
	pane := d.browser()
	current, enabled := d.providers.Find(provider)
	if d.closing || d.pluginUI.show || d.git.show || d.remote.active != "" || d.paneSession(pane) != session ||
		!enabled || !current.Builtin || current.Generation != generation || !d.providers.ScopeAvailable(session.Scope()) ||
		d.preview.full || d.preview.quick {
		return false
	}
	if view := d.preview.markdown; view != nil && view.chooser && view.pane == pane && view.session == session &&
		view.owner.ProviderID == provider && view.owner.Generation == generation && view.kind == kind {
		d.diagramBack()
		return true
	}
	if view := pane.diagrams[kind]; pane.browsingDocuments && pane.kind == kind && view != nil && pane.collectionProvider == provider {
		if diagramDirectoryCanBack(view, session.Workspace.Roots) {
			d.backDiagramFolder(pane, view)
		} else {
			d.showDocumentHistory(pane)
		}
		return true
	}
	return false
}

func invokeDiagramView[Result any](ctx context.Context, d *Desktop, session *library.Session,
	invoke func(func(Result, error))) (Result, error) {
	type response struct {
		result Result
		err    error
	}
	reply := make(chan response, 1)
	d.window.Update(func() {
		if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
			reply <- response{err: err}
			return
		}
		invoke(func(result Result, err error) { reply <- response{result, err} })
	})
	var empty Result
	select {
	case received := <-reply:
		return received.result, received.err
	case <-ctx.Done():
		return empty, ctx.Err()
	case <-session.Context.Done():
		return empty, session.Context.Err()
	case <-d.context.Done():
		return empty, d.context.Err()
	}
}
