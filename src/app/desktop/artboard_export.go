package desktop

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type artboardExportInput struct {
	previewPNGInput
	Event     string `json:"event,omitempty"`
	Value     string `json:"value,omitempty"`
	ScreenID  string `json:"screen_id,omitempty" jsonschema:"screen ID, or omit to export the focused or sole screen"`
	ThemeMode string `json:"theme_mode,omitempty" jsonschema:"active, light or dark"`
}

type artboardExportResult struct {
	previewPNGResult
	Theme *documents.PaletteIdentity `json:"theme,omitempty"`
}

func (d *Desktop) registerArtboardExportTool(server *mcp.Server, session *library.Session, provider, generation string, writes bool) {
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.ui.preview.export_image", Description: "Export one UI Preview screen at its design size. An explicit path requires a writable local grant."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardExportInput) (*mcp.CallToolResult, artboardExportResult, error) {
			if err := input.previewPNGInput.validate(writes); err != nil {
				return nil, artboardExportResult{}, err
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardExportResult, error)) {
				d.saveArtboardPNG(ctx, input, func() bool { return d.activeArtboardView(session, provider, generation) }, complete)
			})
			return nil, result, err
		})
}

func (d *Desktop) exportArtboardPNG() {
	if session := d.preview.session; session != nil {
		d.saveArtboardPNG(session.Context, artboardExportInput{}, func() bool { return d.preview.full },
			func(_ artboardExportResult, err error) {
				if err != nil && !errors.Is(err, context.Canceled) {
					d.report(err)
				}
			})
	}
}

func (d *Desktop) saveArtboardPNG(ctx context.Context, input artboardExportInput, available func() bool,
	complete func(artboardExportResult, error)) {
	preview := &d.preview
	if err := ctx.Err(); err != nil {
		complete(artboardExportResult{}, err)
		return
	}
	session, owner, revision := preview.session, preview.owner, preview.revision
	if !available() || !preview.ready || preview.renderer != "uipreview" || session == nil || d.closing ||
		preview.loading || preview.reloading || preview.diagnostic != "" || preview.choosingOutput ||
		preview.preparingPNG || preview.pngJob != nil {
		complete(artboardExportResult{}, errors.New("the UI Preview canvas is unavailable for export"))
		return
	}
	requested := input.ScreenID
	if requested == "" {
		requested = preview.screen
		if requested == "" && len(preview.screens) == 1 {
			requested = preview.screens[0].ID
		}
	}
	index := slices.IndexFunc(preview.screens, func(screen documents.Screen) bool { return screen.ID == requested })
	if index < 0 {
		complete(artboardExportResult{}, errors.New("select an artboard to export"))
		return
	}
	mode := artboardThemeMode(input.ThemeMode)
	if mode == "" {
		mode = preview.pane.artboardTheme.current()
	}
	if !mode.valid() {
		complete(artboardExportResult{}, errors.New("invalid artboard theme mode"))
		return
	}
	palette := d.palette(mode.effectiveDark())
	root, ok := d.paneRoot(preview.pane, preview.entry.RootID)
	if !ok {
		complete(artboardExportResult{}, errors.New("the UI Preview source is no longer mounted"))
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		complete(artboardExportResult{}, err)
		return
	}
	current := func() bool {
		return preview.revision == revision && preview.session == session && preview.owner == owner && available() && !d.closing
	}
	compiler, screen, body := d.runtime.Documents, preview.screens[index], preview.body
	preview.preparingPNG = true
	go func() {
		defer end()
		prepare, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(session.Context, cancel)
		defer stop()
		source, _, err := compiler.Prepare(prepare, "uipreview", []byte(body), session.Workspace, root,
			documents.CompileOptions{Palette: palette, Screen: requested})
		d.window.Update(func() {
			preview.preparingPNG = false
			if err == nil && !current() {
				err = errors.New("the UI Preview export view changed during preparation")
			}
			if err != nil {
				complete(artboardExportResult{}, err)
				return
			}
			scene := documents.Scene{Revision: revision, SVG: source.Body,
				Width: screen.Width, Height: screen.Height, NativeSize: true}
			d.savePreparedPNG(ctx, session, scene, screen.ID, int(math.Ceil(screen.Width)), int(math.Ceil(screen.Height)),
				input.previewPNGInput, current, func(png previewPNGResult, err error) {
					complete(artboardExportResult{previewPNGResult: png, Theme: source.Palette}, err)
				})
		})
	}()
}
