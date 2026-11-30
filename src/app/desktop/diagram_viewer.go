package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func (d *Desktop) diagramViewer(c *ui.Context, width float32) {
	preview := &d.preview
	title, path := diagramTitle(preview.entry.Name, preview.body), preview.entry.Relative+":1"
	if view := preview.markdown; view != nil {
		block := view.document.Blocks[view.index]
		title, path = block.Title, fmt.Sprintf("%s:%d", view.entry.Relative, block.Line)
	}
	label := func(key string) string { return surfaceLabel(c.Locale(), diagramKey(preview.diagramKind(), key)) }
	const padding = 6
	contentWidth := max(0, width-2*padding)
	d.bindViewerShortcuts(c, false)
	ui.Column(c.Key("diagram-viewer")).Fill().Padding(padding).Gap(4).Children(func() {
		ui.Row(c.Key("diagram-toolbar")).MinHeight(34).FillWidth().Wrap().GapX(10).GapY(4).AlignItems(ui.Center).Children(func() {
			back := d.documentBackLabel(c, label("back"))
			shortcutTooltip(c, diagramTextButton(c, "diagram-back", back, false).MaxWidth(contentWidth).Clip(),
				back, "return_to_files").OnClick(d.returnFromPreview)
			d.diagramTargetButton(c, -1, "previous", "back")
			d.diagramTargetButton(c, 1, "next", "forward")
			ui.Text(c.Key("diagram-title"), title).SingleLine().MinWidth(0).Shrink(1)
			ui.Text(c, path).SingleLine().MinWidth(0).TextColor(c.Theme().TextMuted).Grow(1).Shrink(1)
			if preview.ready {
				d.diagramZoomControls(c)
			}
			source := "source"
			if preview.source {
				source = "hide_source"
			}
			diagramTextButton(c, "diagram-source", label(source), preview.body == "").
				OnClick(func() { d.setDiagramSourceVisible(nil) })
			exportDisabled := !d.diagramExportReady() || d.previewExportBusy()
			viewerExportMenu(c.Key("diagram-export"), exportDisabled, d.exportDiagramPNG, d.exportDiagramSVG)
			diagramTextButton(c, "diagram-refresh", label("refresh"), preview.loading || preview.reloading).
				OnClick(d.refreshDiagramPreview)
		})
		if preview.loading {
			key := "loading"
			if preview.ready {
				key = "updating"
			}
			ui.Text(c, label(key)).SingleLine().TextColor(c.Theme().TextMuted)
		} else if preview.diagnostic != "" {
			ui.Text(c.Key("preview-diagnostic"), diagramDiagnosticLine(preview.diagnostic)).SingleLine().
				FillWidth().MinWidth(0).TextColor(c.Theme().TextMuted).Tooltip(preview.diagnostic)
		}
		ui.Row(c.Key("diagram-content")).Grow(1).MinHeight(0).FillWidth().Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).FillHeight().Background(paletteColors(c).sidebar).Radius(5).Children(func() {
				d.documentBody(c)
			})
			if preview.source {
				ui.Scroll(c.Key("diagram-source-text")).Width(min(380, contentWidth/2)).FillHeight().Padding(8).Children(func() {
					ui.Text(c, preview.body).Selectable()
				})
			}
		})
	})
}

func diagramDiagnosticLine(diagnostic string) string {
	line, details, _ := strings.Cut(strings.TrimSpace(diagnostic), "\n")
	if details == "" || !strings.HasPrefix(line, "Parse error") {
		return line
	}
	return strings.TrimSuffix(line, ":") + " · " + strings.TrimSpace(details[strings.LastIndexByte(details, '\n')+1:])
}

func diagramTitle(filename, body string) string {
	// Standalone Mermaid files use the original YAML title or the filename.
	first, body, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(body, "\ufeff")), "\n")
	if strings.TrimSpace(first) != "---" {
		return filename
	}
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}
		if value, found := strings.CutPrefix(line, "title:"); found {
			if value = strings.Trim(strings.TrimSpace(value), `"'`); value != "" {
				return value
			}
		}
	}
	return filename
}

func diagramControlLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.framework.viewer."+key)
}

func diagramToolbarButton(c *ui.Context, key, label string, disabled bool) ui.Element {
	button := ui.ButtonBase(c.Key(key)).Height(28).Shrink(0).Radius(4).Center().Label(label).
		Disabled(disabled).DimDisabled(false)
	if !disabled {
		switch {
		case button.Pressed():
			button.Background(c.Theme().SurfacePressed)
		case button.Hovered():
			button.Background(c.Theme().SurfaceHover)
		}
	}
	return button
}

func diagramTextButton(c *ui.Context, key, label string, disabled bool) ui.Element {
	return diagramToolbarButton(c, key, label, disabled).Padding(0, 12).Children(func() {
		ui.Text(c, label).SingleLine().TextColor(diagramButtonInk(c, disabled)).Role(ui.RoleNone).PassThrough()
	})
}

func diagramButtonInk(c *ui.Context, disabled bool) ui.Color {
	if disabled {
		return paletteColors(c).disabled
	}
	return c.Theme().Text
}

func (d *Desktop) diagramTargetButton(c *ui.Context, direction int, key, icon string) {
	label := diagramControlLabel(c, key)
	disabled := d.diagramNeighbor(direction) < 0 && !d.canPageDiagramTarget(direction)
	if d.preview.followsFileOrder() {
		disabled = !d.preview.canStepFile(direction)
	}
	button := diagramToolbarButton(c, "diagram-"+key, label, disabled).Size(28, 28)
	shortcutTooltip(c, button, label, key+"_item").Children(func() {
		d.applicationIcon(c, icon, 16).Disabled(disabled).PassThrough()
	}).OnClick(func() { d.runViewerShortcut(key + "_item") })
}

func (d *Desktop) diagramNeighbor(direction int) int {
	preview := &d.preview
	if view := preview.markdown; view != nil {
		if view.reading || preview.markdownRequest != nil {
			return -1
		}
		index := view.index + direction
		if view.chooser && index >= 0 && index < len(view.document.Blocks) {
			return index
		}
		if !view.chooser && view.origin != nil {
			return view.origin.neighbor(direction)
		}
		return -1
	}
	pane := preview.pane
	if pane == nil || preview.returnTo == returnToHistory || pane.kind != preview.entry.Type.ID || (direction != -1 && direction != 1) {
		return -1
	}
	index := slices.IndexFunc(pane.rows, func(row library.Reference) bool { return row.ID == preview.entry.ID })
	if index < 0 {
		return -1
	}
	for index += direction; index >= 0 && index < len(pane.rows); index += direction {
		if !pane.rows[index].Directory {
			return index
		}
	}
	return -1
}

func (d *Desktop) stepDiagram(direction int) {
	preview := &d.preview
	revision := preview.revision
	current := func() bool { return !d.closing && preview.revision == revision }
	d.navigateDiagramTarget(d.context, direction, current, func(_ bool, err error) {
		if err != nil && !errors.Is(err, context.Canceled) && current() && preview.markdown != nil {
			preview.diagnostic = d.markdownProblem(preview.markdown, err)
		}
	})
}

func (d *Desktop) navigateDiagramTarget(ctx context.Context, direction int, current func() bool,
	complete func(bool, error)) {
	preview := &d.preview
	if ctx.Err() != nil || !current() {
		complete(false, context.Canceled)
		return
	}
	if !preview.full || preview.loading || preview.session == nil {
		complete(false, nil)
		return
	}
	index := d.diagramNeighbor(direction)
	if index < 0 {
		if d.canPageDiagramTarget(direction) {
			view := preview.markdown
			d.loadDiagramPage(view.pane, view.origin.browser, false, func(err error) {
				if err != nil {
					complete(false, err)
					return
				}
				d.navigateDiagramTarget(ctx, direction, current, complete)
			})
			return
		}
		complete(false, nil)
		return
	}
	sourceVisible := preview.source
	keepSource := func() bool {
		sourceVisible = preview.source
		return current()
	}
	finish := func(_ diagramPresentation, err error) {
		if err == nil {
			preview.source = sourceVisible
		}
		complete(err == nil, err)
	}
	if view := preview.markdown; view != nil {
		if view.chooser {
			d.openMarkdownBlockIf(ctx, view, index, keepSource, finish)
		} else {
			d.openDiagramItem(ctx, view.pane, view.origin.browser, index, true, keepSource, finish)
		}
		return
	}
	pane, session, kind, provider := preview.pane, preview.session, preview.pane.kind, preview.owner.ProviderID
	id := pane.rows[index].ID
	go func() {
		entry, err := session.Catalog.Find(ctx, id)
		d.window.Update(func() {
			if ctx.Err() != nil || !current() || d.paneSession(pane) != session {
				complete(false, context.Canceled)
				return
			}
			if err != nil {
				complete(false, err)
				return
			}
			if entry.Type.ID != kind || entry.Type.Provider != provider {
				complete(false, library.ErrSourceRevision)
				return
			}
			d.openDiagramSourceIf(ctx, pane, entry, provider, kind, "", "", nil, keepSource, finish)
		})
	}()
}

func (d *Desktop) setDiagramSourceVisible(visible *bool) bool {
	if visible == nil {
		d.preview.source = !d.preview.source
	} else {
		d.preview.source = *visible
	}
	return d.preview.source
}

func (d *Desktop) handleDiagramInput(event documents.DiagramInput) {
	d.window.Update(func() {
		if d.preview.revision != event.Revision || d.closing {
			return
		}
		if event.Action != "viewport" {
			d.runViewerShortcut(event.Action)
			return
		}
		if !d.preview.full || d.preview.renderer != "mermaid" {
			return
		}
		d.preview.diagramScale, d.preview.diagramFitScale = event.Scale, event.FitScale
		d.preview.diagramPosition = documents.ViewportPosition{Scale: event.Scale, X: event.CenterX, Y: event.CenterY}
		if complete := d.preview.diagramViewportWait[event.RequestID]; complete != nil {
			delete(d.preview.diagramViewportWait, event.RequestID)
			complete(event, nil)
		}
	})
}

func (d *Desktop) diagramZoomControls(c *ui.Context) {
	preview := &d.preview
	scale := preview.diagramScale
	scene, _ := preview.bridge.Snapshot()
	density := documents.DiagramRasterFor(scene).Scale
	minimum, maximum := diagramZoomBounds(density, preview.diagramFitScale)
	position := math.Log2(scale/density) * 100
	shortcutTooltip(c, diagramTextButton(c, "diagram-zoom-out", "−", scale <= minimum), diagramControlLabel(c, "zoom_out"), "zoom_out").
		OnClick(func() { d.report(d.applyDiagramViewport("zoom_out", 0, "")) })
	graphiteSlider(c.Key("diagram-zoom"), &position, math.Log2(minimum/density)*100, math.Log2(maximum/density)*100).
		Width(90).Label(diagramControlLabel(c, "zoom")).OnChange(func() {
		d.report(d.applyDiagramViewport("set_scale", math.Exp2(position/100), ""))
	})
	shortcutTooltip(c, diagramTextButton(c, "diagram-zoom-in", "+", scale >= maximum), diagramControlLabel(c, "zoom_in"), "zoom_in").
		OnClick(func() { d.report(d.applyDiagramViewport("zoom_in", 0, "")) })
	percent := fmt.Sprintf("%.0f%%", scale/density*100)
	if scale/density < 0.01 {
		percent = fmt.Sprintf("%.1f%%", scale/density*100)
	}
	ui.Text(c.Key("diagram-scale"), percent).Width(48).SingleLine()
	fit := diagramControlLabel(c, "fit")
	shortcutTooltip(c, diagramTextButton(c, "diagram-fit", fit, false), fit, "fit").
		OnClick(func() { d.report(d.applyDiagramViewport("fit", 0, "")) })
}

func (d *Desktop) exportDiagramPNG() {
	if session := d.preview.session; session != nil {
		d.saveDiagramPNG(session.Context, diagramExportInput{}, nil, func(_ previewPNGResult, err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				d.report(err)
			}
		})
	}
}
