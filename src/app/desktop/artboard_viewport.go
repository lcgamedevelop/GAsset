package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type artboardViewportInput struct {
	Action string   `json:"action,omitempty" jsonschema:"fit, zoom_in, zoom_out, or set_scale"`
	Event  string   `json:"event,omitempty" jsonschema:"click, change, resize, pan, or wheel"`
	ViewID *string  `json:"view_id,omitempty"`
	Scale  *float64 `json:"scale,omitempty"`
	X      *float64 `json:"x,omitempty"`
	Y      *float64 `json:"y,omitempty"`
	DX     *float64 `json:"dx,omitempty"`
	DY     *float64 `json:"dy,omitempty"`
	Delta  *float64 `json:"delta,omitempty"`
	Width  *float64 `json:"width,omitempty"`
	Height *float64 `json:"height,omitempty"`
}

func (input artboardViewportInput) request() (documents.ViewportRequest, error) {
	action := input.Action
	if action == "" {
		action = input.Event
	}
	request := documents.ViewportRequest{Action: action}
	errCoordinate := errors.New("invalid UI Preview viewport coordinate")
	coordinate := func(value *float64, minimum float64) bool {
		return value != nil && *value >= minimum && *value <= 1_000_000
	}
	switch action {
	case "fit", "zoom_in", "zoom_out":
	case "set_scale":
		if input.Scale == nil || !(*input.Scale > 0) || math.IsInf(*input.Scale, 0) {
			return documents.ViewportRequest{}, errors.New("set_scale requires a positive finite scale")
		}
		request.Scale = *input.Scale
	case "pan":
		if !coordinate(input.DX, -1_000_000) || !coordinate(input.DY, -1_000_000) {
			return documents.ViewportRequest{}, errCoordinate
		}
		request.Canvas = &documents.CanvasMotion{DX: *input.DX, DY: *input.DY}
	case "wheel", "click":
		if !coordinate(input.X, -1_000_000) || !coordinate(input.Y, -1_000_000) {
			return documents.ViewportRequest{}, errCoordinate
		}
		request.Canvas = &documents.CanvasMotion{X: *input.X, Y: *input.Y}
		if action == "wheel" {
			if !coordinate(input.Delta, -1_000_000) {
				return documents.ViewportRequest{}, errCoordinate
			}
			request.Canvas.Delta = *input.Delta
		}
	case "resize":
		if !coordinate(input.Width, 1) || !coordinate(input.Height, 1) {
			return documents.ViewportRequest{}, errCoordinate
		}
		request.Canvas = &documents.CanvasMotion{Width: *input.Width, Height: *input.Height}
	default:
		return documents.ViewportRequest{}, errors.New("unknown UI Preview viewport action")
	}
	return request, nil
}

func (d *Desktop) registerArtboardViewportTool(server *mcp.Server, session *library.Session, provider, generation string) {
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "viewport", Description: "Fit, zoom, pan, click, or report the layout size of the active UI Preview canvas."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardViewportInput) (*mcp.CallToolResult, artboardViewState, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			id := rand.Text()
			defer func() { d.window.Update(func() { delete(d.preview.artboardViewportWait, id) }) }()
			active := func() bool { return d.activeArtboardView(session, provider, generation) }
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardViewState, error)) {
				if !active() || !d.preview.ready || d.preview.loading || d.preview.web == nil {
					complete(artboardViewState{}, errInactiveArtboardView)
					return
				}
				if input.ViewID != nil && *input.ViewID != d.preview.revision {
					complete(d.artboardState(true), nil)
					return
				}
				request, err := input.request()
				if err != nil {
					complete(artboardViewState{}, err)
					return
				}
				preview := &d.preview
				if preview.artboardViewportWait == nil {
					preview.artboardViewportWait = make(map[string]func(documents.CanvasInput, error))
				}
				preview.artboardViewportWait[id] = func(event documents.CanvasInput, err error) {
					if err == nil && !active() {
						err = errInactiveArtboardView
					}
					if err != nil {
						complete(artboardViewState{}, err)
						return
					}
					state := d.artboardState(true)
					state.Viewport = event.Viewport
					complete(state, nil)
				}
				request.RequestID = id
				if err := d.applyArtboardViewport(request); err != nil {
					delete(preview.artboardViewportWait, id)
					complete(artboardViewState{}, err)
				}
			})
			return nil, result, err
		})
}

func (d *Desktop) applyArtboardViewport(request documents.ViewportRequest) error {
	preview := &d.preview
	if !preview.ready || preview.web == nil {
		return errors.New("the UI Preview canvas is not ready")
	}
	request.Revision = preview.revision
	return preview.bridge.Viewport(preview.web.Page(), request)
}

func (d *Desktop) currentArtboardChrome() documents.ArtboardStyle {
	colors := d.colors(mygo.Theme.IsDark())
	ink := previewColor(colors.text)
	return documents.ArtboardStyle{
		Background: previewColor(colors.window), Surface: previewColor(colors.surface),
		Text: ink, Focus: ink,
	}
}

func (d *Desktop) refreshArtboardChrome() {
	if d.preview.ready && d.preview.web != nil {
		style := d.currentArtboardChrome()
		d.applyArtboardViewport(documents.ViewportRequest{Action: "style", ArtboardStyle: &style})
	}
}

func (d *Desktop) handleArtboardViewportInput(event documents.CanvasInput) {
	if event.ScreenID == nil && event.RequestID == "" {
		d.window.Invalidate()
		return
	}
	d.window.Update(func() {
		preview := &d.preview
		if d.closing || !preview.full || preview.renderer != "uipreview" || preview.revision != event.Revision {
			return
		}
		if event.ScreenID != nil && (*event.ScreenID == "" || slices.ContainsFunc(preview.screens,
			func(screen documents.Screen) bool { return screen.ID == *event.ScreenID })) {
			preview.screen = *event.ScreenID
		}
		if complete := preview.artboardViewportWait[event.RequestID]; complete != nil {
			delete(preview.artboardViewportWait, event.RequestID)
			complete(event, nil)
		}
	})
}

func (d *Desktop) cancelArtboardViewport() {
	for id, complete := range d.preview.artboardViewportWait {
		delete(d.preview.artboardViewportWait, id)
		complete(documents.CanvasInput{}, errors.New("the UI Preview canvas changed"))
	}
}
