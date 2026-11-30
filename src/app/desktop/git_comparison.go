package desktop

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitComparisonView struct {
	result  sdk.ComparisonResult
	picture [2]*ui.Bitmap
	mode    int
	camera  gitCompareCamera
}

func readGitComparison(ctx context.Context, client gitproject.Client, repo, commit, path string, staged, visual, dark bool) (
	sdk.Difference, *gitComparisonView, error) {
	if !visual {
		result, err := client.Diff(ctx, repo, commit, path, staged)
		return result, nil, err
	}
	result, pictures, err := client.Compare(ctx, repo, commit, path, staged, dark)
	if err != nil {
		return sdk.Difference{}, nil, err
	}
	view := &gitComparisonView{result: result}
	for i, picture := range pictures {
		if len(picture) == 0 {
			continue
		}
		view.picture[i], err = decodeComparison(picture)
		if err != nil {
			side := &view.result.BeforeSide
			if i == 1 {
				side = &view.result.AfterSide
			}
			side.Diagnostic = err.Error()
		}
	}
	return result.Difference, view, nil
}

func decodeComparison(data []byte) (*ui.Bitmap, error) {
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if size.Width < 1 || size.Height < 1 || size.Width > comparison.PreviewEdge || size.Height > comparison.PreviewEdge {
		return nil, errors.New("the comparison image exceeds the preview dimensions")
	}
	return ui.DecodeBitmap(data)
}

func (d *Desktop) retireGitComparison(isActive func(id, generation string) bool) {
	view := d.git.comparison
	if view == nil || !view.result.Visual || view.result.ProviderID == "" ||
		isActive(view.result.ProviderID, view.result.ProviderGeneration) {
		return
	}
	view.picture = [2]*ui.Bitmap{}
	view.result.Visual = false
	view.result.Diagnostic = comparison.ErrProviderUnavailable
}

func (d *Desktop) clearGitDiff() {
	d.git.diff, d.git.comparison, d.git.lastDiff = nil, nil, sdk.Difference{}
}

func (d *Desktop) publishGitComparison(result sdk.Difference, current *gitComparisonView) {
	if last := d.git.comparison; last != nil && last.result.Visual && current != nil {
		current.mode = last.mode
		current.camera = last.camera
		current.camera.dragging = false
	}
	d.git.comparison = current
	if current == nil || current.result.Text {
		d.showGitDiff(result)
	} else {
		d.git.diff = nil
	}
}

func (g *gitState) visualComparison() bool {
	return g.comparison != nil && g.comparison.result.Visual &&
		(g.comparison.mode == 0 || !g.comparison.result.Text)
}

func (d *Desktop) gitComparisonToggle(c *ui.Context) {
	selection := d.git.comparison
	if selection == nil || !selection.result.Visual || !selection.result.Text {
		return
	}
	colors := paletteColors(c)
	tabs := ui.TabsBase(c.Key("git-comparison-mode"), &selection.mode, 2)
	tabs.List.Gap(2).Shrink(0).Children(func() {
		for index, name := range []string{"compare_visual", "compare_text"} {
			label := gitLabel(c, name)
			tab := tabs.Tab(index).Height(24).Padding(0, 9).Center().Radius(4).Label(label)
			if index == selection.mode {
				tab.Background(colors.selected)
			} else if tab.Hovered() {
				tab.Background(colors.hover)
			}
			tab.Children(func() {
				ui.Text(c, label).SingleLine().Role(ui.RoleNone).PassThrough()
			})
		}
	})
}

func (d *Desktop) gitComparisonText(c *ui.Context, old, updated string) {
	if view := d.git.comparison; view != nil {
		colors := paletteColors(c)
		for i, side := range []sdk.ComparisonSide{view.result.BeforeSide, view.result.AfterSide} {
			label := []string{old, updated}[i]
			if side.State == "missing" || side.State == "unavailable" {
				ui.Text(c.Key(label), gitLabel(c, label)+" · "+gitComparisonSideMessage(c, side)).
					Padding(3, 8).SingleLine().MinWidth(0).TextColor(colors.muted)
			}
		}
		if view.result.Diagnostic != "" {
			gitComparisonHint(c, view.result.Diagnostic)
		}
		if view.result.Binary && d.git.diff == nil {
			gitComparisonHint(c, gitLabel(c, "binary"))
		}
	}
	if d.git.diff != nil {
		editor.DiffView(c, d.git.diff).Grow(1).MinHeight(0).MinWidth(0).Label(gitLabel(c, "diff_viewport"))
	}
}

func (d *Desktop) gitComparisonPictures(c *ui.Context, old, updated string, rowHeight float32) {
	view := d.git.comparison
	colors := paletteColors(c)
	ui.Row(c.Key("compare-zoom")).FillWidth().MinWidth(0).Height(30).Shrink(0).Padding(0, 7).Gap(5).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(colors.divider).Children(func() {
		label := gitLabel(c, "compare_linked")
		if d.git.view == 0 {
			label = gitLabel(c, "compare_pinned")
		}
		settingsLine(c, label).Grow(1).TextColor(colors.muted)
		ui.Button(c.Key("zoom-out"), "−").Label(gitLabel(c, "compare_zoom_out")).Tooltip(gitLabel(c, "compare_zoom_out")).
			Height(24).OnClick(func() { view.camera.zoom(1/1.25, 0, 0) })
		ui.Button(c.Key("zoom-in"), "+").Label(gitLabel(c, "compare_zoom_in")).Tooltip(gitLabel(c, "compare_zoom_in")).
			Height(24).OnClick(func() { view.camera.zoom(1.25, 0, 0) })
		ui.Button(c.Key("fit"), gitLabel(c, "compare_fit")).Height(24).OnClick(func() { view.camera = gitCompareCamera{} })
	})
	if view.result.Diagnostic != "" && view.picture[0] == nil && view.picture[1] == nil {
		gitComparisonHint(c, view.result.Diagnostic)
	}
	ui.Row(c.Key("comparison-pair")).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Children(func() {
		for index, side := range []sdk.ComparisonSide{view.result.BeforeSide, view.result.AfterSide} {
			label := gitLabel(c, []string{old, updated}[index])
			column := ui.Column(c.Key(index)).Grow(1).Basis(0).FillHeight().MinWidth(0).MinHeight(0).Clip()
			if index == 0 {
				column.BorderWidth(0, 1, 0, 0).BorderColor(colors.divider)
			}
			column.Children(func() {
				ui.Row(c.Key("snapshot")).FillWidth().Height(rowHeight).Shrink(0).Padding(0, 8).AlignItems(ui.Center).
					Background(colors.raised).Children(func() {
					caption := label
					if strings.Contains([]string{old, updated}[index], "commit") || old == "head" && index == 0 {
						if len(side.Revision) >= 7 {
							caption += " · " + side.Revision[:7]
						}
					}
					settingsLine(c, caption).Bold().Tooltip(side.Path + " · " + side.Revision)
				})
				if picture := view.picture[index]; picture != nil {
					d.gitComparisonViewport(c, picture, label, &view.camera)
					if side.Diagnostic != "" {
						gitComparisonHint(c, side.Diagnostic)
					}
				} else {
					ui.Column(c.Key("snapshot-status")).Grow(1).MinWidth(0).Padding(10).Center().Children(func() {
						gitComparisonHint(c, gitComparisonSideMessage(c, side))
					})
				}
			})
		}
	})
}

func gitComparisonSideMessage(c *ui.Context, side sdk.ComparisonSide) string {
	if side.State == "missing" {
		return gitLabel(c, "compare_missing")
	}
	if side.Diagnostic != "" {
		return side.Diagnostic
	}
	return gitLabel(c, "compare_unavailable")
}

func gitComparisonHint(c *ui.Context, message string) {
	ui.Text(c, gitError(c, message, false)).MinWidth(0).SingleLine().
		Padding(4, 8).TextColor(paletteColors(c).muted).Tooltip(message)
}

type gitCompareCamera struct {
	scale, x, y  float32
	lastX, lastY float32
	dragging     bool
}

func (v gitCompareCamera) factor() float32 { return max(1, v.scale) }

func (v *gitCompareCamera) zoom(factor, x, y float32) {
	current := v.factor()
	v.scale = max(1, min(8, current*factor))
	k := v.scale / current
	v.x, v.y = x-(x-v.x)*k, y-(y-v.y)*k
	v.clamp()
}

func (v *gitCompareCamera) clamp() {
	margin := (v.factor() - 1) / 2
	v.x, v.y = max(-margin, min(margin, v.x)), max(-margin, min(margin, v.y))
}

func (v *gitCompareCamera) input(event ui.InputEvent, bounds ui.Rect) bool {
	width, height := max(1, bounds.W), max(1, bounds.H)
	switch event.Kind {
	case ui.InputScroll:
		if event.DY == 0 {
			return false
		}
		v.zoom(float32(math.Exp(-float64(event.DY)*0.007)), event.X/width-0.5, event.Y/height-0.5)
	case ui.InputZoom:
		v.zoom(event.Scale, event.X/width-0.5, event.Y/height-0.5)
	case ui.InputPointerDown:
		if event.Button != 0 {
			return false
		}
		v.dragging, v.lastX, v.lastY = true, event.X, event.Y
	case ui.InputPointerMove:
		if !v.dragging {
			return false
		}
		v.x += (event.X - v.lastX) / width
		v.y += (event.Y - v.lastY) / height
		v.lastX, v.lastY = event.X, event.Y
		v.clamp()
	case ui.InputPointerUp:
		v.dragging = false
	default:
		return false
	}
	return true
}

func (d *Desktop) gitComparisonViewport(c *ui.Context, picture *ui.Bitmap, label string, camera *gitCompareCamera) {
	box := ui.Box(c.Key("picture")).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Clip().
		Role(ui.RoleImage).Label(label).Background(paletteColors(c).window).Cursor(ui.CursorGrab)
	if camera.dragging {
		box.Cursor(ui.CursorGrabbing)
	}
	layout := ui.Local(box, "comparison-viewport-bounds", func() ui.Rect { return ui.Rect{} })
	box.HandleInput(func(event ui.InputEvent) bool { return camera.input(event, *layout) })
	box.Draw(func(p *ui.Painter, bounds ui.Rect) {
		*layout = bounds
		w, h := picture.Size()
		if w == 0 || h == 0 || bounds.W <= 14 || bounds.H <= 14 {
			return
		}
		fit := min((bounds.W-14)/float32(w), (bounds.H-14)/float32(h))
		width, height := float32(w)*fit*camera.factor(), float32(h)*fit*camera.factor()
		target := ui.Rect{
			X: bounds.X + (bounds.W-width)/2 + camera.x*bounds.W,
			Y: bounds.Y + (bounds.H-height)/2 + camera.y*bounds.H,
			W: width, H: height,
		}
		p.Clip(bounds, 0, func() { p.Image(picture, target, ui.Contain) })
	})
}
