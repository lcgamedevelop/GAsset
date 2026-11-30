package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type diagramExportInput struct {
	diagramViewInput
	previewPNGInput
}

func (d *Desktop) registerDiagramExportTool(server *mcp.Server, session *library.Session, provider, generation, kind string, writes bool) {
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "export_image"), Description: "Save the entire rendered diagram to PNG. Providing a path requires a writable local grant."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramExportInput) (*mcp.CallToolResult, previewPNGResult, error) {
			if err := input.previewPNGInput.validate(writes); err != nil {
				return nil, previewPNGResult{}, err
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(previewPNGResult, error)) {
				d.saveDiagramPNG(ctx, input, func() bool { return d.activeDiagramView(session, provider, generation, kind) }, complete)
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "export_svg"), Description: "Save the complete rendered diagram to SVG. Providing a path requires a writable local grant."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input previewSVGInput) (*mcp.CallToolResult, previewSVGResult, error) {
			if err := input.validate(writes); err != nil {
				return nil, previewSVGResult{}, err
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(previewSVGResult, error)) {
				d.saveDiagramSVG(ctx, input, func() bool { return d.activeDiagramView(session, provider, generation, kind) }, complete)
			})
			return nil, result, err
		})
}

func (d *Desktop) saveDiagramPNG(ctx context.Context, input diagramExportInput, available func() bool,
	complete func(previewPNGResult, error)) {
	preview := &d.preview
	if err := ctx.Err(); err != nil {
		complete(previewPNGResult{}, err)
		return
	}
	scene, ready := preview.bridge.Snapshot()
	session, owner, revision := preview.session, preview.owner, preview.revision
	if !ready || session == nil || !d.diagramExportReady() || d.previewExportBusy() || (available != nil && !available()) {
		complete(previewPNGResult{}, errors.New("the diagram has no image available for export"))
		return
	}
	raster := documents.DiagramRasterFor(scene)
	current := func() bool {
		return preview.revision == revision && preview.session == session && preview.owner == owner && (available == nil || available())
	}
	d.savePreparedPNG(ctx, session, scene, "", raster.Width, raster.Height, input.previewPNGInput, current, complete)
}

func (d *Desktop) diagramExportReady() bool {
	preview := &d.preview
	return !d.closing && preview.ready && !preview.loading && !preview.reloading && preview.diagnostic == ""
}

func (d *Desktop) exportDiagramSVG() {
	preview := &d.preview
	session, owner, kind := preview.session, preview.owner, preview.diagramKind()
	if session == nil {
		return
	}
	current := func() bool { return d.activeDiagramView(session, owner.ProviderID, owner.Generation, kind) }
	d.saveDiagramSVG(session.Context, previewSVGInput{}, current, d.reportSVGAdmission)
}

func (d *Desktop) saveDiagramSVG(ctx context.Context, input previewSVGInput, active func() bool,
	complete func(previewSVGResult, error)) {
	if err := ctx.Err(); err != nil {
		complete(previewSVGResult{}, err)
		return
	}
	preview := &d.preview
	scene, ready := preview.bridge.Snapshot()
	session, revision := preview.session, preview.revision
	if !ready || session == nil || !d.diagramExportReady() || d.previewExportBusy() || !active() {
		complete(previewSVGResult{}, errors.New("the diagram has no SVG available for export"))
		return
	}
	current := func() bool {
		return preview.revision == revision && d.diagramExportReady() && active()
	}
	d.savePreparedSVG(ctx, session, scene, input, current, complete)
}
