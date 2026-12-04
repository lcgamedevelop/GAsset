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
	url           string
	width, height float64
	definition    string
}

func (drawing *screenDrawing) image(ctx context.Context, input documents.CompileInput, asset Asset) imageSource {
	if source, ok := drawing.images[asset]; ok {
		return source
	}
	var source imageSource
	if input.ReadAsset != nil && drawing.assetBytes < documents.SourceLimit {
		data, err := input.ReadAsset(ctx, asset.Root, asset.Path, min(assetLimit, documents.SourceLimit-drawing.assetBytes))
		if err == nil {
			drawing.assetBytes += len(data)
			if config, _, err := media.Dimensions(bytes.NewReader(data)); err == nil &&
				int64(config.Width)*int64(config.Height) <= assetPixelLimit {
				source.url, _ = media.DataURL(data)
				source.width, source.height = float64(config.Width), float64(config.Height)
			}
		}
	}
	drawing.images[asset] = source
	return source
}

func (drawing *screenDrawing) drawImage(ctx context.Context, input documents.CompileInput, svg *strings.Builder,
	index int, layer Layer) error {
	source := drawing.image(ctx, input, layer.Asset)
	if source.url == "" {
		missingAsset(svg, index, layer, layer.Asset.Path)
		return nil
	}
	tinted := layer.Tint != "" && layer.Tint != "#FFFFFF" && layer.Tint != "#FFFFFFFF"
	if tinted {
		writeImageFilter(svg, index, layer.Tint)
	}
	if layer.Slice == nil {
		fit := "xMidYMid meet"
		switch layer.Fit {
		case "cover":
			fit = "xMidYMid slice"
		case "stretch":
			fit = "none"
		}
		if svg.Len()+len(source.url)+256 > documents.SourceLimit {
			return errors.New("the compiled artboard exceeds the SVG size limit")
		}
		fmt.Fprintf(svg, `<image x="%g" y="%g" width="%g" height="%g" preserveAspectRatio="%s" href="%s"/>`,
			layer.X, layer.Y, layer.Width, layer.Height, fit, source.url)
	} else {
		if layer.Slice.Left+layer.Slice.Right >= source.width || layer.Slice.Top+layer.Slice.Bottom >= source.height {
			return fmt.Errorf("slice borders for image %q leave no source center", layer.ID)
		}
		if source.definition == "" {
			if svg.Len()+len(source.url)+256 > documents.SourceLimit {
				return errors.New("the compiled artboard exceeds the SVG size limit")
			}
			source.definition = fmt.Sprintf("bitmap-%d", index)
			fmt.Fprintf(svg, `<defs><image id="%s" width="%g" height="%g" preserveAspectRatio="none" href="%s"/></defs>`,
				source.definition, source.width, source.height, source.url)
			drawing.images[layer.Asset] = source
		}
		drawNineSlice(svg, layer, source)
	}
	if tinted {
		svg.WriteString("</g>")
	}
	return nil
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
			fmt.Fprintf(svg, `<svg x="%g" y="%g" width="%g" height="%g" viewBox="%g %g %g %g" preserveAspectRatio="none" overflow="hidden"><use href="#%s"/></svg>`,
				layer.X+targetX[column], layer.Y+targetY[row], dw, dh, sourceX[column], sourceY[row], sw, sh, source.definition)
		}
	}
}
