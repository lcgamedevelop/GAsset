package desktop

import "github.com/egoist/mygo/ui"

const (
	workspaceInset         float32 = 8
	workspaceCompactHeight float32 = 144
)

func workspaceInsets(width, height float32) (horizontal, vertical float32) {
	if width >= 160 {
		horizontal = workspaceInset
	}
	if height >= workspaceCompactHeight+2*workspaceInset {
		vertical = workspaceInset
	}
	return
}

func workspaceTableHeaderHeight(c *ui.Context, height float32) float32 {
	if height < workspaceCompactHeight {
		return max(24, c.Theme().FontSize+8)
	}
	return max(32, c.Theme().FontSize+12)
}

func workspaceFrame(c *ui.Context, element ui.Element) ui.Element {
	colors := paletteColors(c)
	return element.MinWidth(0).MinHeight(0).Background(colors.surface).
		Border(1, colors.divider).Radius(c.Theme().Radius).Clip()
}

func workspaceTableFrame(c *ui.Context, headerHeight float32) ui.Element {
	colors := paletteColors(c)
	theme := *c.Theme()
	// MyGo gives the table header eight spacing units.
	theme.Spacing = headerHeight / 8
	theme.Border, theme.Accent, theme.InactiveAccent, theme.AccentText = colors.divider, colors.selected, colors.selected, colors.text
	return workspaceFrame(c, ui.Themed(c, &theme)).Draw(func(p *ui.Painter, rect ui.Rect) {
		rect.H = min(rect.H, headerHeight)
		p.Fill(rect, colors.raised, 0)
	})
}
