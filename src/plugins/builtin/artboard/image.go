package artboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
)

type imageSource struct {
	definition    string
	width, height float64
}

func (drawing *screenDrawing) defineImage(ctx context.Context, input documents.CompileInput, svg *strings.Builder,
	index int, asset Asset) (imageSource, error) {
	if input.ReadAsset == nil || drawing.assetBytes >= documents.SourceLimit {
		return imageSource{}, nil
	}
	data, err := input.ReadAsset(ctx, asset.Root, asset.Path, min(assetLimit, documents.SourceLimit-drawing.assetBytes))
	if err != nil {
		return imageSource{}, nil
	}
	drawing.assetBytes += len(data)
	config, _, err := media.Dimensions(bytes.NewReader(data))
	if err != nil || int64(config.Width)*int64(config.Height) > assetPixelLimit {
		return imageSource{}, nil
	}
	url, err := media.DataURL(data)
	if err != nil {
		return imageSource{}, nil
	}
	if svg.Len()+len(url)+256 > documents.SourceLimit {
		return imageSource{}, errors.New("the compiled artboard exceeds the SVG size limit")
	}
	source := imageSource{definition: fmt.Sprintf("bitmap-%d", index), width: float64(config.Width), height: float64(config.Height)}
	fmt.Fprintf(svg, `<defs><image id="%s" width="%g" height="%g" preserveAspectRatio="none" href="`,
		source.definition, source.width, source.height)
	svg.WriteString(url)
	svg.WriteString(`"/></defs>`)
	return source, nil
}

func (drawing *screenDrawing) drawImage(ctx context.Context, input documents.CompileInput, svg *strings.Builder,
	index int, layer Layer) error {
	source, known := drawing.images[layer.Asset]
	if !known {
		var err error
		source, err = drawing.defineImage(ctx, input, svg, index, layer.Asset)
		if err != nil {
			return err
		}
		drawing.images[layer.Asset] = source
	}
	if source.definition == "" {
		missingAsset(svg, index, layer, layer.Asset.Path)
		return nil
	}
	if slice := layer.Slice; slice != nil && (slice.Left+slice.Right >= source.width || slice.Top+slice.Bottom >= source.height) {
		return fmt.Errorf("slice borders for image %q leave no source center", layer.ID)
	}
	tinted := layer.Tint != "" && layer.Tint != "#FFFFFF" && layer.Tint != "#FFFFFFFF"
	if tinted {
		writeImageFilter(svg, index, layer.Tint)
	}
	if layer.Slice != nil {
		drawNineSlice(svg, layer, source)
	} else {
		fit := "xMidYMid meet"
		switch layer.Fit {
		case "cover":
			fit = "xMidYMid slice"
		case "stretch":
			fit = "none"
		}
		source.drawRegion(svg, imageRect{layer.X, layer.Y, layer.Width, layer.Height},
			imageRect{width: source.width, height: source.height}, fit)
	}
	if tinted {
		svg.WriteString("</g>")
	}
	return nil
}

type imageRect struct {
	x, y, width, height float64
}

func (source imageSource) drawRegion(svg *strings.Builder, target, crop imageRect, fit string) {
	fmt.Fprintf(svg, `<svg x="%g" y="%g" width="%g" height="%g" viewBox="%g %g %g %g" preserveAspectRatio="%s" overflow="hidden"><use href="#%s"/></svg>`,
		target.x, target.y, target.width, target.height, crop.x, crop.y, crop.width, crop.height, fit, source.definition)
}

func writeImageFilter(svg *strings.Builder, index int, tint string) {
	hex := strings.TrimPrefix(tint, "#")
	if len(hex) == 6 {
		hex += "FF"
	}
	fmt.Fprintf(svg, `<defs><filter id="tint-%d" color-interpolation-filters="sRGB"><feComponentTransfer>`, index)
	for i, channel := range "RGBA" {
		value, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		fmt.Fprintf(svg, `<feFunc%c type="linear" slope="%g"/>`, channel, float64(value)/255)
	}
	fmt.Fprintf(svg, `</feComponentTransfer></filter></defs><g filter="url(#tint-%d)">`, index)
}

func slicePositions(length, start, end float64) [4]float64 {
	if start+end > length {
		start = length * start / (start + end)
		return [4]float64{0, start, start, length}
	}
	return [4]float64{0, start, length - end, length}
}

func drawNineSlice(svg *strings.Builder, layer Layer, source imageSource) {
	slice := layer.Slice
	sourceX := slicePositions(source.width, slice.Left, slice.Right)
	sourceY := slicePositions(source.height, slice.Top, slice.Bottom)
	targetX := slicePositions(layer.Width, slice.Left*slice.Scale, slice.Right*slice.Scale)
	targetY := slicePositions(layer.Height, slice.Top*slice.Scale, slice.Bottom*slice.Scale)
	for row := range 3 {
		sh, dh := sourceY[row+1]-sourceY[row], targetY[row+1]-targetY[row]
		if sh <= 0 || dh <= 0 {
			continue
		}
		for column := range 3 {
			sw, dw := sourceX[column+1]-sourceX[column], targetX[column+1]-targetX[column]
			if sw <= 0 || dw <= 0 {
				continue
			}
			target := imageRect{layer.X + targetX[column], layer.Y + targetY[row], dw, dh}
			crop := imageRect{sourceX[column], sourceY[row], sw, sh}
			source.drawRegion(svg, target, crop, "none")
		}
	}
}
