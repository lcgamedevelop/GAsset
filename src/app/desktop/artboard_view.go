package desktop

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func previewColor(color ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B)
}

func (d *Desktop) artboardViewer(c *ui.Context, width float32) {
	preview := &d.preview
	label := func(key string) string { return surfaceLabel(c.Locale(), artboardToolPrefix+key) }
	d.bindViewerShortcuts(c, false)
	ui.Column(c.Key("artboard-viewer")).Fill().MinHeight(0).Padding(6).Gap(4).Children(func() {
		toolbar := ui.Row(c.Key("artboard-toolbar")).FillWidth().Gap(6).AlignItems(ui.Center)
		if width < 900*settingsScale(c) {
			toolbar.MinHeight(34).Wrap()
		} else {
			toolbar.Height(34)
		}
		toolbar.Children(func() {
			back := d.documentBackLabel(c, label("back"))
			shortcutTooltip(c, diagramTextButton(c, "artboard-back", back, false), back, "return_to_files").OnClick(d.returnFromPreview)
			d.artboardArrow(c, -1, "artboard-previous", surfaceLabel(c.Locale(), "gasset.framework.viewer.previous"), "back")
			d.artboardArrow(c, 1, "artboard-next", surfaceLabel(c.Locale(), "gasset.framework.viewer.next"), "forward")
			if !preview.artboardDirect {
				ui.Text(c.Key("artboard-title"), preview.entry.Name).SingleLine().MinWidth(0).Shrink(1)
			}
			d.artboardPaletteMenu(c)
			if preview.artboardDirect {
				d.artboardCanvasMenu(c)
			}
			ui.Spacer(c)
			if len(preview.screens) != 0 {
				d.artboardScreenMenu(c, label("all_screens"))
			}
			if preview.ready {
				d.artboardZoomControls(c, label("fit"))
			}
			disabled := !preview.ready || preview.loading || preview.reloading || preview.diagnostic != "" ||
				d.previewExportBusy() || (preview.screen == "" && len(preview.screens) != 1)
			viewerExportMenu(c.Key("artboard-export"), disabled, d.exportArtboardPNG, nil)
		})
		if preview.loading {
			ui.Text(c, label("loading")).SingleLine().TextColor(c.Theme().TextMuted)
		} else if preview.diagnostic != "" {
			ui.Text(c.Key("preview-diagnostic"), preview.diagnostic).FillWidth().SingleLine().TextColor(c.Theme().TextMuted)
		}
		if preview.web != nil {
			view := ui.WebView(c.Key("graphic-document"), preview.web).Grow(1).FillWidth()
			if !preview.ready {
				view.Opacity(0)
			}
		}
	})
}

func (d *Desktop) artboardArrow(c *ui.Context, direction int, key, label, icon string) {
	disabled := !d.artboardCanNavigate(direction)
	if d.preview.followsFileOrder() {
		disabled = !d.preview.canStepFile(direction)
	}
	id := "next_item"
	if direction < 0 {
		id = "previous_item"
	}
	shortcutTooltip(c, diagramToolbarButton(c, key, label, disabled).Size(28, 28), label, id).Children(func() {
		d.applicationIcon(c, icon, 16).Disabled(disabled).PassThrough()
	}).OnClick(func() { d.runViewerShortcut(id) })
}

func (d *Desktop) artboardNeighbor(direction int) int {
	pane := d.preview.pane
	if pane == nil || d.preview.returnTo == returnToHistory || d.preview.artboardDirect || d.preview.loading || d.preview.reloading {
		return -1
	}
	if origin := d.preview.artboardOrigin; origin != nil {
		return origin.neighbor(direction)
	}
	index := slices.IndexFunc(pane.rows, func(row library.Reference) bool { return row.ID == d.preview.entry.ID })
	if index < 0 {
		return -1
	}
	for index += direction; index >= 0 && index < len(pane.rows); index += direction {
		row := pane.rows[index]
		if !row.Directory && !row.Ignored && !row.Symlink && strings.EqualFold(filepath.Ext(row.Name), ".uipreview") {
			return index
		}
	}
	return -1
}

func (d *Desktop) artboardCanPage(direction int) bool {
	preview := &d.preview
	origin := preview.artboardOrigin
	return direction == 1 && origin != nil && origin.browser.location == origin.location &&
		!preview.loading && !preview.reloading && !origin.location.incomplete &&
		origin.location.problem == "" && origin.location.cursor != ""
}

func (d *Desktop) artboardCanNavigate(direction int) bool {
	return d.artboardNeighbor(direction) >= 0 || d.artboardCanPage(direction)
}

func (d *Desktop) closeArtboardPreview() {
	pane := d.preview.pane
	d.closeDocumentPreview()
	if pane != nil && pane == d.browser() && pane.kind == "artboard" {
		if view := pane.diagrams[pane.kind]; view != nil && view.dirty {
			d.refreshPane(pane)
		}
	}
}

func (d *Desktop) artboardScreenMenu(c *ui.Context, all string) {
	preview := &d.preview
	selected := all
	for _, screen := range preview.screens {
		if screen.ID == preview.screen {
			selected = screen.Name
			break
		}
	}
	choose := func(id string) {
		if preview.session != nil {
			d.focusArtboardScreen(preview.session.Context, id, d.report)
		}
	}
	ui.MenuButton(c.Key("artboard-screens"), selected, func(menu *ui.Menu) {
		if menu.Item(all).ID("all").Checked(preview.screen == "").Chosen() {
			choose("")
		}
		for _, screen := range preview.screens {
			if menu.Item(screen.Name).ID("screen-" + screen.ID).Checked(screen.ID == preview.screen).Chosen() {
				choose(screen.ID)
			}
		}
	}).Width(155).MinWidth(80).Disabled(preview.loading || preview.reloading)
}

func (d *Desktop) artboardZoomControls(c *ui.Context, fit string) {
	preview := &d.preview
	const minimum, maximum = 0.001, 8.0
	zoom := preview.bridge.CanvasViewport(preview.revision).Scale
	position := math.Log2(zoom) * 100
	change := func(action string, scale float64) {
		d.report(d.applyArtboardViewport(documents.ViewportRequest{Action: action, Scale: scale}))
	}
	shortcutTooltip(c, diagramTextButton(c, "artboard-zoom-out", "−", zoom <= minimum), diagramControlLabel(c, "zoom_out"), "zoom_out").
		OnClick(func() { change("zoom_out", 0) })
	graphiteSlider(c.Key("artboard-zoom"), &position, math.Log2(minimum)*100, math.Log2(maximum)*100).
		Width(90).Label(diagramControlLabel(c, "zoom")).OnChange(func() { change("set_scale", math.Exp2(position/100)) })
	shortcutTooltip(c, diagramTextButton(c, "artboard-zoom-in", "+", zoom >= maximum), diagramControlLabel(c, "zoom_in"), "zoom_in").
		OnClick(func() { change("zoom_in", 0) })
	ui.Text(c.Key("artboard-scale"), fmt.Sprintf("%.0f%%", zoom*100)).Width(42).SingleLine()
	shortcutTooltip(c, diagramTextButton(c, "artboard-fit", fit, false), fit, "fit").OnClick(func() { change("fit", 0) })
}
