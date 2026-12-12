package artboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

var lucideIcons = sync.OnceValue(loadLucide)

type iconSet struct {
	font   *sfnt.Font
	glyphs map[string]string
}

func loadLucide() iconSet {
	iconFont, err := assets.Read("rendering/artboard/Lucide-CUI.ttf")
	if err != nil {
		return iconSet{}
	}
	face, err := sfnt.Parse(iconFont)
	if err != nil {
		return iconSet{}
	}
	iconGlyphs, err := assets.Read("rendering/artboard/icon-glyphs.json")
	if err != nil {
		return iconSet{}
	}
	var glyphs map[string]string
	if err := json.Unmarshal(iconGlyphs, &glyphs); err != nil {
		return iconSet{}
	}
	return iconSet{font: face, glyphs: glyphs}
}

func drawIcon(body *strings.Builder, layer Layer) bool {
	const view = 24
	artwork := rendering.FileTreeIcon(layer.Icon)
	if artwork == "" {
		artwork = rendering.DocumentIcon(layer.Icon)
	}
	if artwork != "" {
		size := min(layer.Width, layer.Height)
		fmt.Fprintf(body, `<g transform="translate(%g %g) scale(%g)" color="%s">%s</g>`,
			layer.X+(layer.Width-size)/2, layer.Y+(layer.Height-size)/2, size/view, layer.Color, artwork)
		return true
	}
	switch layer.Icon {
	case "tree", "split", "horizontal":
		size := min(layer.Width, layer.Height)
		fmt.Fprintf(body, `<g transform="translate(%g %g) scale(%g)" fill="none" stroke="%s" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">`,
			layer.X+(layer.Width-size)/2, layer.Y+(layer.Height-size)/2, size/view, layer.Color)
		switch layer.Icon {
		case "tree":
			body.WriteString(`<path d="M5 3v15h5M5 7h5"/><rect x="10" y="4" width="10" height="6" rx="1"/><rect x="10" y="15" width="10" height="6" rx="1"/>`)
		case "split":
			body.WriteString(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M12 4v16"/>`)
		case "horizontal":
			body.WriteString(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 12h18"/>`)
		}
		body.WriteString("</g>")
		return true
	}
	lucide := lucideIcons()
	glyph := lucide.glyphs[layer.Icon]
	if glyph == "" {
		return false
	}
	var buf sfnt.Buffer
	glyphIndex, err := lucide.font.GlyphIndex(&buf, []rune(glyph)[0])
	if err != nil || glyphIndex == 0 {
		return false
	}
	scale := fixed.Int26_6(view * 64)
	bounds, _, err := lucide.font.GlyphBounds(&buf, glyphIndex, scale, font.HintingNone)
	if err != nil {
		return false
	}
	segments, err := lucide.font.LoadGlyph(&buf, glyphIndex, scale, nil)
	if err != nil {
		return false
	}
	centerX := real(bounds.Min.X+bounds.Max.X) / 2
	centerY := real(bounds.Min.Y+bounds.Max.Y) / 2
	factor := min(layer.Width, layer.Height) / view
	fmt.Fprintf(body, `<path fill="%s" transform="translate(%g %g) scale(%g)" d="`,
		layer.Color, layer.X+layer.Width/2-centerX*factor, layer.Y+layer.Height/2-centerY*factor, factor)
	drawGlyph(body, segments, 0, 0)
	body.WriteString(`"/>`)
	return true
}

func real(value fixed.Int26_6) float64 {
	return float64(value) / 64
}

func drawGlyph(body *strings.Builder, glyph []sfnt.Segment, x, baseline float64) {
	for _, edge := range glyph {
		points := edge.Args
		switch edge.Op {
		case sfnt.SegmentOpMoveTo:
			fmt.Fprintf(body, "M%g %g", x+real(points[0].X), baseline+real(points[0].Y))
		case sfnt.SegmentOpLineTo:
			fmt.Fprintf(body, "L%g %g", x+real(points[0].X), baseline+real(points[0].Y))
		case sfnt.SegmentOpQuadTo:
			fmt.Fprintf(body, "Q%g %g %g %g", x+real(points[0].X), baseline+real(points[0].Y),
				x+real(points[1].X), baseline+real(points[1].Y))
		case sfnt.SegmentOpCubeTo:
			fmt.Fprintf(body, "C%g %g %g %g %g %g", x+real(points[0].X), baseline+real(points[0].Y),
				x+real(points[1].X), baseline+real(points[1].Y), x+real(points[2].X), baseline+real(points[2].Y))
		}
	}
}
