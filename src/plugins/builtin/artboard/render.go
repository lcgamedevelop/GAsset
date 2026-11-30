package artboard

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const assetLimit = 16 << 20
const assetPixelLimit = 8_847_360

// Compile prepares the requested screen or the desktop canvas as an offline SVG.
func Compile(ctx context.Context, input documents.CompileInput) (documents.CompileResult, error) {
	canvas, err := Parse(strings.NewReader(input.Body))
	if err != nil {
		return documents.CompileResult{}, err
	}
	if len(canvas.Screens) == 0 {
		return documents.CompileResult{}, errors.New("the UI Preview canvas has no screens")
	}
	screen := canvas.Screens[0]
	if input.Screen != "" {
		var found bool
		for _, candidate := range canvas.Screens {
			if candidate.ID == input.Screen {
				screen, found = candidate, true
				break
			}
		}
		if !found {
			return documents.CompileResult{}, errors.New("the requested artboard screen does not exist")
		}
	}
	screens := make([]documents.Screen, 0, len(canvas.Screens))
	usesPalette := false
	for _, available := range canvas.Screens {
		screens = append(screens, documents.Screen{ID: available.ID, Name: available.Name,
			X: available.X, Y: available.Y, Width: available.Width, Height: available.Height})
		for _, layer := range available.Layers {
			usesPalette = usesPalette || strings.HasPrefix(layer.Color, "role:")
		}
	}
	var svg strings.Builder
	palette := input.Palette
	if palette.ID == "" {
		palette = preferences.DefaultPalette(input.Dark)
	}
	drawing := screenDrawing{images: make(map[Asset]string), fonts: make(map[Asset]*sfnt.Font), colors: palette.Colors}
	if input.AllScreens {
		left, top := canvas.Screens[0].X, canvas.Screens[0].Y
		right, bottom := left, top
		for _, board := range canvas.Screens {
			left, top = min(left, board.X), min(top, board.Y)
			right, bottom = max(right, board.X+board.Width), max(bottom, board.Y+board.Height)
		}
		fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="%g %g %g %g">`,
			right-left, bottom-top, left, top, right-left, bottom-top)
		for _, board := range canvas.Screens {
			if err := drawing.draw(ctx, input, &svg, board, true); err != nil {
				return documents.CompileResult{}, err
			}
		}
		svg.WriteString("</svg>")
	} else if err := drawing.draw(ctx, input, &svg, screen, false); err != nil {
		return documents.CompileResult{}, err
	}
	result := documents.CompileResult{Body: svg.String(), Screens: screens}
	if usesPalette {
		identity := documents.IdentifyPalette(palette)
		result.Palette = &identity
	}
	return result, ctx.Err()
}

type screenDrawing struct {
	images                map[Asset]string
	fonts                 map[Asset]*sfnt.Font
	colors                [15]uint32
	assetBytes, nextLayer int
}

func (drawing *screenDrawing) draw(ctx context.Context, input documents.CompileInput, svg *strings.Builder,
	screen Screen, positioned bool) error {
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"`)
	if positioned {
		fmt.Fprintf(svg, ` x="%g" y="%g" overflow="hidden"`, screen.X, screen.Y)
	}
	fmt.Fprintf(svg, ` width="%g" height="%g" viewBox="0 0 %g %g"><title>`,
		screen.Width, screen.Height, screen.Width, screen.Height)
	escapeText(svg, screen.Name)
	svg.WriteString("</title>")
	for _, layer := range screen.Layers {
		index := drawing.nextLayer
		drawing.nextLayer++
		if err := ctx.Err(); err != nil {
			return err
		}
		if role, ok := strings.CutPrefix(layer.Color, "role:"); ok {
			if index, known := preferences.PaletteRole(role); known {
				layer.Color = fmt.Sprintf("#%06x", drawing.colors[index])
			}
		}
		if layer.Opacity == 0 {
			continue
		}
		fmt.Fprintf(svg, `<g opacity="%g">`, layer.Opacity)
		switch layer.Kind {
		case "rect":
			fmt.Fprintf(svg, `<rect x="%g" y="%g" width="%g" height="%g" rx="%g" fill="%s"/>`,
				layer.X, layer.Y, layer.Width, layer.Height, layer.Radius, layer.Color)
		case "image":
			url, ok := drawing.images[layer.Asset]
			if !ok {
				if input.ReadAsset != nil && drawing.assetBytes < documents.SourceLimit {
					data, err := input.ReadAsset(ctx, layer.Asset.Root, layer.Asset.Path, min(assetLimit, documents.SourceLimit-drawing.assetBytes))
					if err == nil {
						drawing.assetBytes += len(data)
						if config, _, err := media.Dimensions(bytes.NewReader(data)); err == nil &&
							int64(config.Width)*int64(config.Height) <= assetPixelLimit {
							url, _ = media.DataURL(data)
						}
					}
				}
				drawing.images[layer.Asset] = url
			}
			if url == "" {
				missingAsset(svg, index, layer, layer.Asset.Path)
			} else {
				fit := "xMidYMid meet"
				if layer.Fit == "cover" {
					fit = "xMidYMid slice"
				} else if layer.Fit == "stretch" {
					fit = "none"
				}
				fmt.Fprintf(svg, `<image x="%g" y="%g" width="%g" height="%g" preserveAspectRatio="%s" href="`,
					layer.X, layer.Y, layer.Width, layer.Height, fit)
				if svg.Len()+len(url)+8 > documents.SourceLimit {
					return errors.New("the compiled artboard exceeds the SVG size limit")
				}
				svg.WriteString(url)
				svg.WriteString(`"/>`)
			}
		case "icon":
			if !drawIcon(svg, layer) {
				missingAsset(svg, index, layer, layer.Icon)
			}
		case "text":
			var face *sfnt.Font
			if layer.Asset.Path != "" {
				var seen bool
				face, seen = drawing.fonts[layer.Asset]
				if !seen && input.ReadAsset != nil && drawing.assetBytes < documents.SourceLimit {
					data, err := input.ReadAsset(ctx, layer.Asset.Root, layer.Asset.Path, min(assetLimit, documents.SourceLimit-drawing.assetBytes))
					if err == nil {
						drawing.assetBytes += len(data)
						face, _ = sfnt.Parse(data)
					}
					drawing.fonts[layer.Asset] = face
				}
			}
			drawText(svg, index, layer, face)
		}
		svg.WriteString("</g>")
		if svg.Len() > documents.SourceLimit {
			return errors.New("the compiled artboard exceeds the SVG size limit")
		}
	}
	svg.WriteString("</svg>")
	return nil
}

func escapeText(svg *strings.Builder, text string) {
	_ = xml.EscapeText(svg, []byte(text))
}

func clipLayer(svg *strings.Builder, index int, layer Layer) {
	fmt.Fprintf(svg, `<defs><clipPath id="layer-%d"><rect x="%g" y="%g" width="%g" height="%g"/></clipPath></defs><g clip-path="url(#layer-%d)">`,
		index, layer.X, layer.Y, layer.Width, layer.Height, index)
}

func missingAsset(svg *strings.Builder, index int, layer Layer, name string) {
	fmt.Fprintf(svg, `<rect x="%g" y="%g" width="%g" height="%g" fill="#aaaaaa" fill-opacity=".18"/>`,
		layer.X, layer.Y, layer.Width, layer.Height)
	layer.Text, layer.FontSize, layer.Font, layer.Align, layer.Color = name, 12, "body", "left", "#777777"
	drawText(svg, index, layer, nil)
}

func drawText(svg *strings.Builder, index int, layer Layer, face *sfnt.Font) {
	clipLayer(svg, index, layer)
	x, alignment := layer.X, "start"
	switch layer.Align {
	case "center":
		x, alignment = layer.X+layer.Width/2, "middle"
	case "right":
		x, alignment = layer.X+layer.Width, "end"
	}
	family, weight := "system-ui, sans-serif", 400
	switch layer.Font {
	case "mono":
		family = "monospace"
	case "medium":
		weight = 500
	}
	lineHeight, baselineOffset := layer.FontSize, 0.0
	if face != nil {
		metrics, err := face.Metrics(nil, fixed.Int26_6(layer.FontSize*64), font.HintingNone)
		if err != nil {
			face = nil
		} else {
			lineHeight = max(lineHeight, real(metrics.Ascent+metrics.Descent))
			// Mounted glyph outlines are relative to the alphabetic baseline.
			baselineOffset = real(metrics.Ascent-metrics.Descent) / 2
		}
	}
	spacing := max(layer.FontSize*1.2, lineHeight)
	// Allow for rounding when an exact decimal height fits the last line.
	fitting := max(1, int(math.Floor((layer.Height-lineHeight)/spacing+1e-9))+1)
	lines := min(strings.Count(layer.Text, "\n")+1, fitting)
	center := layer.Y + (layer.Height-float64(lines-1)*spacing)/2
	for line := range strings.SplitSeq(layer.Text, "\n") {
		if face == nil || !drawFontLine(svg, face, layer, line, x, center+baselineOffset) {
			fmt.Fprintf(svg, `<text x="%g" y="%g" text-anchor="%s" alignment-baseline="central" font-family="%s" font-weight="%d" font-size="%g" fill="%s" xml:space="preserve">`,
				x, center, alignment, family, weight, layer.FontSize, layer.Color)
			escapeText(svg, line)
			svg.WriteString("</text>")
		}
		lines--
		if lines == 0 {
			break
		}
		center += spacing
	}
	svg.WriteString("</g>")
}

func drawFontLine(svg *strings.Builder, face *sfnt.Font, layer Layer, line string, x, baseline float64) bool {
	ppem := fixed.Int26_6(layer.FontSize * 64)
	var buffer sfnt.Buffer
	var glyphs []sfnt.GlyphIndex
	var positions []float64
	var advance float64
	var previous sfnt.GlyphIndex
	for _, runeValue := range line {
		index, err := face.GlyphIndex(&buffer, runeValue)
		if err != nil || index == 0 {
			return false
		}
		if previous != 0 {
			kern, _ := face.Kern(&buffer, previous, index, ppem, font.HintingNone)
			advance += real(kern)
		}
		positions = append(positions, advance)
		glyphs = append(glyphs, index)
		width, err := face.GlyphAdvance(&buffer, index, ppem, font.HintingNone)
		if err != nil {
			return false
		}
		advance += real(width)
		previous = index
	}
	switch layer.Align {
	case "center":
		x -= advance / 2
	case "right":
		x -= advance
	}
	var path strings.Builder
	for i, glyph := range glyphs {
		if x+positions[i] > layer.X+layer.Width {
			break
		}
		edges, err := face.LoadGlyph(&buffer, glyph, ppem, nil)
		if err != nil {
			return false
		}
		drawGlyph(&path, edges, x+positions[i], baseline)
		if path.Len() > documents.SourceLimit {
			return false
		}
	}
	if path.Len() != 0 {
		fmt.Fprintf(svg, `<path fill="%s" d="%s"/>`, layer.Color, path.String())
	}
	return true
}
