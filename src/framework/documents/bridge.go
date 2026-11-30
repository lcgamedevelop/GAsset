package documents

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const SourceLimit = 32 << 20

type Source struct {
	Revision           string            `json:"revision"`
	Kind               string            `json:"kind"`
	Body               string            `json:"body"`
	Screens            []Screen          `json:"screens,omitempty"`
	Palette            *PaletteIdentity  `json:"-"`
	InitialViewport    *ViewportPosition `json:"initialViewport,omitempty"`
	PreserveViewport   bool              `json:"preserveViewport,omitempty"`
	DiagramCanvasColor string            `json:"diagramCanvasColor,omitempty"`
	DiagramStartLine   int               `json:"diagramStartLine,omitempty"`
	DiagramKind        string            `json:"diagramKind,omitempty"`
	Artboard           bool              `json:"artboard,omitempty"`
	ArtboardScreenID   string            `json:"artboardScreenId,omitempty"`
	ArtboardStyle      *ArtboardStyle    `json:"artboardStyle,omitempty"`
	Shortcuts          []ViewerShortcut  `json:"shortcuts,omitempty"`
}

type ViewerShortcut struct {
	Action       string `json:"action"`
	Code         string `json:"code"`
	Meta         bool   `json:"meta,omitempty"`
	Ctrl         bool   `json:"ctrl,omitempty"`
	Alt          bool   `json:"alt,omitempty"`
	Shift        bool   `json:"shift,omitempty"`
	PreserveText bool   `json:"preserveText,omitempty"`
}

type ArtboardStyle struct {
	Background string `json:"background"`
	Surface    string `json:"surface"`
	Text       string `json:"text"`
	Focus      string `json:"focus"`
}

type Scene struct {
	Revision   string  `json:"revision"`
	SVG        string  `json:"svg"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	NativeSize bool    `json:"nativeSize,omitempty"`
}

type ViewportRequest struct {
	Action        string           `json:"action"`
	Scale         float64          `json:"scale,omitempty"`
	MinScale      float64          `json:"minScale,omitempty"`
	MaxScale      float64          `json:"maxScale,omitempty"`
	Revision      string           `json:"revision,omitempty"`
	RequestID     string           `json:"requestId,omitempty"`
	Canvas        *CanvasMotion    `json:"canvas,omitempty"`
	ArtboardStyle *ArtboardStyle   `json:"artboardStyle,omitempty"`
	Shortcuts     []ViewerShortcut `json:"shortcuts,omitempty"`
}

// DiagramInput carries diagram viewport changes and document shortcut actions.
type DiagramInput struct {
	Revision  string  `json:"revision"`
	Action    string  `json:"action"`
	Scale     float64 `json:"scale,omitempty"`
	FitScale  float64 `json:"fitScale,omitempty"`
	CenterX   float64 `json:"centerX,omitempty"`
	CenterY   float64 `json:"centerY,omitempty"`
	RequestID string  `json:"requestId,omitempty"`
}

type CanvasPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type ViewportPosition struct {
	Scale float64 `json:"scale"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
}

type CanvasViewport struct {
	Offset CanvasPoint `json:"offset"`
	Scale  float64     `json:"scale"`
	Width  float64     `json:"width"`
	Height float64     `json:"height"`
}

func (v CanvasViewport) Position() ViewportPosition {
	if v.Scale <= 0 || v.Width <= 0 || v.Height <= 0 {
		return ViewportPosition{}
	}
	return ViewportPosition{Scale: v.Scale, X: (v.Width/2 - v.Offset.X) / v.Scale, Y: (v.Height/2 - v.Offset.Y) / v.Scale}
}

type CanvasMotion struct {
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	DX     float64 `json:"dx,omitempty"`
	DY     float64 `json:"dy,omitempty"`
	Delta  float64 `json:"delta,omitempty"`
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
}

type CanvasInput struct {
	Revision  string         `json:"revision"`
	Viewport  CanvasViewport `json:"viewport"`
	ScreenID  *string        `json:"screenId,omitempty"`
	RequestID string         `json:"requestId,omitempty"`
}

type Bridge struct {
	mu            sync.Mutex
	page          *mygo.Page
	source        Source
	scene         Scene
	notify        func(string)
	input         func(DiagramInput)
	revision      *mygo.Event[string]
	viewport      *mygo.Event[ViewportRequest]
	canvas        CanvasViewport
	canvasChanged func(CanvasInput)
	pngPage       *mygo.Page
	pngJob        *PNGJob
}

func NewBridge() *Bridge {
	bridge := &Bridge{
		revision: mygo.NewEvent[string]("gasset-document"),
		viewport: mygo.NewEvent[ViewportRequest]("gasset-viewport"),
	}
	mygo.BindAs("Documents", &pageMethods{bridge: bridge})
	mygo.Protocol.HandleFunc("gasset-png", bridge.servePNG)
	return bridge
}

func (b *Bridge) Viewport(page *mygo.Page, request ViewportRequest) error {
	return b.viewport.EmitPage(page, request)
}

// ApplyShortcuts updates the current document's native allowlist and WebView
// keys without reloading the document or changing its viewport.
func (b *Bridge) ApplyShortcuts(revision string, bindings []ViewerShortcut) error {
	b.mu.Lock()
	page := b.page
	if page == nil || revision == "" || revision != b.source.Revision {
		b.mu.Unlock()
		return nil
	}
	b.source.Shortcuts = bindings
	b.mu.Unlock()
	return b.Viewport(page, ViewportRequest{Action: "shortcuts", Revision: revision, Shortcuts: bindings})
}

func (b *Bridge) Show(page *mygo.Page, source Source, notify func(string), input func(DiagramInput), canvasChanged func(CanvasInput)) {
	b.mu.Lock()
	preserve := source.PreserveViewport && page == b.page && b.scene.Revision != "" && b.scene.Revision == b.source.Revision
	b.page, b.source, b.notify = page, source, notify
	b.input = input
	b.canvasChanged = canvasChanged
	if preserve {
		b.scene.Revision = source.Revision
	} else {
		b.scene = Scene{}
		b.canvas = CanvasViewport{Scale: 1}
	}
	b.mu.Unlock()
	_ = b.revision.EmitPage(page, source.Revision)
}

func (b *Bridge) Clear() {
	b.mu.Lock()
	page, source := b.page, b.source
	b.source, b.scene, b.notify = Source{}, Scene{}, nil
	b.input = nil
	b.canvasChanged = nil
	b.canvas = CanvasViewport{Scale: 1}
	b.mu.Unlock()
	if page != nil && source.Revision != "" {
		_ = b.Viewport(page, ViewportRequest{Action: "clear", Revision: source.Revision})
	}
}

func (b *Bridge) Snapshot() (Scene, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scene, b.scene.Revision != "" && b.scene.Revision == b.source.Revision
}

func (b *Bridge) CanvasViewport(revision string) CanvasViewport {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.source.Artboard && revision != "" && revision == b.source.Revision {
		return b.canvas
	}
	return CanvasViewport{Scale: 1}
}

type pageMethods struct{ bridge *Bridge }

func (m *pageMethods) ReportCanvasViewport(ctx context.Context, input CanvasInput) error {
	viewport := input.Viewport
	if !(viewport.Scale > 0 && viewport.Width >= 0 && viewport.Height >= 0) {
		return errors.New("invalid canvas extent or scale")
	}
	for _, value := range [...]float64{viewport.Scale, viewport.Width, viewport.Height, viewport.Offset.X, viewport.Offset.Y} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return errors.New("invalid canvas position")
		}
	}
	b := m.bridge
	b.mu.Lock()
	var changed func(CanvasInput)
	if caller := mygo.CallerPage(ctx); caller != nil && caller == b.page &&
		input.Revision != "" && input.Revision == b.source.Revision && b.source.Artboard {
		if b.canvas != viewport || input.RequestID != "" || input.ScreenID != nil {
			b.canvas = viewport
			changed = b.canvasChanged
		}
	}
	b.mu.Unlock()
	if changed != nil {
		changed(input)
	}
	return nil
}

func (m *pageMethods) DiagramInput(ctx context.Context, event DiagramInput) error {
	switch event.Action {
	case "viewport":
		if !(event.Scale > 0 && event.FitScale > 0) || math.IsInf(event.Scale, 0) || math.IsInf(event.FitScale, 0) {
			return errors.New("invalid diagram scale")
		}
		if math.IsNaN(event.CenterX) || math.IsNaN(event.CenterY) || math.IsInf(event.CenterX, 0) || math.IsInf(event.CenterY, 0) {
			return errors.New("invalid diagram center")
		}
	case "previous_item", "next_item", "return_to_files", "zoom_in", "zoom_out", "fit", "actual_size", "find_in_preview":
	default:
		return errors.New("unknown diagram input")
	}
	b := m.bridge
	b.mu.Lock()
	input := b.input
	valid := mygo.CallerPage(ctx) == b.page && b.page != nil && event.Revision != "" && event.Revision == b.source.Revision
	if valid && event.Action != "viewport" {
		valid = slices.ContainsFunc(b.source.Shortcuts, func(binding ViewerShortcut) bool { return binding.Action == event.Action })
	}
	b.mu.Unlock()
	if valid && input != nil {
		input(event)
	}
	return nil
}

func (m *pageMethods) Current(ctx context.Context) (Source, error) {
	b := m.bridge
	b.mu.Lock()
	defer b.mu.Unlock()
	if caller := mygo.CallerPage(ctx); caller == nil || caller != b.page || b.source.Revision == "" {
		return Source{}, errors.New("preview is unavailable")
	}
	return b.source, nil
}

func (m *pageMethods) Publish(ctx context.Context, scene Scene, diagnostic string) (*DiagramRaster, error) {
	b := m.bridge
	b.mu.Lock()
	if caller := mygo.CallerPage(ctx); caller == nil || caller != b.page ||
		scene.Revision == "" || scene.Revision != b.source.Revision {
		b.mu.Unlock()
		return nil, errors.New("preview revision expired")
	}
	var raster *DiagramRaster
	if diagnostic == "" {
		if !(scene.Width > 0 && scene.Height > 0) || math.IsInf(scene.Width, 0) || math.IsInf(scene.Height, 0) || len(scene.SVG) > SourceLimit {
			b.mu.Unlock()
			return nil, errors.New("invalid preview extent or size")
		}
		b.scene = scene
		if b.source.DiagramKind != "" {
			geometry := DiagramRasterFor(scene)
			raster = &geometry
		}
	}
	notify := b.notify
	b.mu.Unlock()
	if notify != nil {
		notify(diagnostic)
	}
	return raster, nil
}

func Header(source io.Reader) string {
	lines := bufio.NewScanner(io.LimitReader(source, 32<<10))
	lines.Buffer(make([]byte, 256), 32<<10)
	frontMatter, directive := false, false
	for lines.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
		if line == "---" {
			frontMatter = !frontMatter
			continue
		}
		if frontMatter || line == "" {
			continue
		}
		if directive || strings.HasPrefix(line, "%%{") {
			directive = !strings.Contains(line, "}%%")
			continue
		}
		if strings.HasPrefix(line, "%%") {
			continue
		}
		header, _, _ := strings.Cut(line, " ")
		header, _, _ = strings.Cut(header, "\t")
		switch header {
		case "classDiagram", "classDiagram-v2":
			return "class"
		case "mindmap":
			return "mindmap"
		}
		break
	}
	return ""
}
