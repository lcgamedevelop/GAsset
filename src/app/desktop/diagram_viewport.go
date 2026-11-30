package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type diagramViewportInput struct {
	diagramViewInput
	Action string  `json:"action,omitempty" jsonschema:"fit, zoom_in, zoom_out, or set_scale. Omit to read the viewport"`
	Scale  float64 `json:"scale,omitempty" jsonschema:"positive scale relative to the original image raster for set_scale"`
	ViewID *string `json:"view_id,omitempty"`
}

type diagramViewportResult struct {
	Scale      float64 `json:"scale"`
	FitScale   float64 `json:"fit_scale"`
	CenterX    float64 `json:"center_x"`
	CenterY    float64 `json:"center_y"`
	ResourceID string  `json:"resource_id"`
	BlockID    string  `json:"block_id"`
}

func (d *Desktop) registerDiagramViewportTool(server *mcp.Server, session *library.Session, provider, generation, kind string) {
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "viewport"), Description: "Read, fit, or zoom the current desktop diagram."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramViewportInput) (*mcp.CallToolResult, diagramViewportResult, error) {
			result, err := d.diagramViewportFromMCP(ctx, session, provider, generation, kind, input)
			return nil, result, err
		})
}

func (d *Desktop) diagramViewportFromMCP(ctx context.Context, session *library.Session, provider, generation, kind string,
	input diagramViewportInput) (diagramViewportResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request := rand.Text()
	defer func() { d.window.Update(func() { delete(d.preview.diagramViewportWait, request) }) }()
	unavailable := errors.New("the diagram viewport is unavailable in the granted workspace")
	return invokeDiagramView(ctx, d, session, func(complete func(diagramViewportResult, error)) {
		if !d.activeDiagramView(session, provider, generation, kind) || d.preview.loading || d.preview.reloading {
			complete(diagramViewportResult{}, unavailable)
			return
		}
		preview := &d.preview
		if preview.diagramViewportWait == nil {
			preview.diagramViewportWait = make(map[string]func(documents.DiagramInput, error))
		}
		preview.diagramViewportWait[request] = func(event documents.DiagramInput, err error) {
			if err == nil && !d.activeDiagramView(session, provider, generation, kind) {
				err = unavailable
			}
			if err != nil {
				complete(diagramViewportResult{}, err)
				return
			}
			scene, ready := preview.bridge.Snapshot()
			if !ready {
				complete(diagramViewportResult{}, unavailable)
				return
			}
			density := documents.DiagramRasterFor(scene).Scale
			resourceID, blockID := d.diagramViewTarget()
			complete(diagramViewportResult{Scale: event.Scale / density, FitScale: event.FitScale / density,
				CenterX: event.CenterX * density, CenterY: event.CenterY * density, ResourceID: resourceID, BlockID: blockID}, nil)
		}
		action := input.Action
		if input.ViewID != nil && *input.ViewID != preview.revision {
			action = ""
		}
		if err := d.applyDiagramViewport(action, input.Scale, request); err != nil {
			delete(preview.diagramViewportWait, request)
			complete(diagramViewportResult{}, err)
		}
	})
}

func (d *Desktop) applyDiagramViewport(action string, relativeScale float64, request string) error {
	preview := &d.preview
	scene, ready := preview.bridge.Snapshot()
	if !ready || preview.web == nil {
		return errors.New("the diagram has no ready image")
	}
	input := documents.ViewportRequest{Action: action, Revision: preview.revision, RequestID: request}
	density := documents.DiagramRasterFor(scene).Scale
	input.MinScale, input.MaxScale = diagramZoomBounds(density, preview.diagramFitScale)
	switch action {
	case "", "fit", "zoom_in", "zoom_out":
	case "set_scale":
		if !(relativeScale > 0) || math.IsInf(relativeScale, 0) {
			return errors.New("set_scale requires a positive finite scale")
		}
		input.Scale = max(input.MinScale/density, min(relativeScale, input.MaxScale/density)) * density
	default:
		return errors.New("invalid diagram viewport action")
	}
	return preview.bridge.Viewport(preview.web.Page(), input)
}

func diagramZoomBounds(density, fitScale float64) (float64, float64) {
	return min(0.01*density, fitScale), max(16*density, fitScale)
}

func (d *Desktop) cancelDiagramViewport() {
	err := errors.New("the diagram changed while reading its viewport")
	for id, complete := range d.preview.diagramViewportWait {
		delete(d.preview.diagramViewportWait, id)
		complete(documents.DiagramInput{}, err)
	}
}
