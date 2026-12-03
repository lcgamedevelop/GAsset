package main

import (
	"context"
	"encoding/xml"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	worker.Serve("artboards", worker.Actions{Inspect: inspect, Comparison: "uipreview"})
}

func inspect(ctx context.Context, asset worker.Asset) (sdk.Inspection, error) {
	if strings.EqualFold(filepath.Ext(asset.Relative), ".uipreview") {
		canvas, err := artboard.Parse(asset.File)
		if err != nil {
			return sdk.Inspection{}, err
		}
		if len(canvas.Screens) == 0 {
			return sdk.Inspection{}, ctx.Err()
		}
		screen := canvas.Screens[0]
		return sdk.Inspection{Title: screen.Name, Width: int(screen.Width + 0.5), Height: int(screen.Height + 0.5)}, ctx.Err()
	}
	var metadata struct {
		Title   string `xml:"title"`
		Width   string `xml:"width,attr"`
		Height  string `xml:"height,attr"`
		ViewBox string `xml:"viewBox,attr"`
	}
	decoder := xml.NewDecoder(io.LimitReader(asset.File, documents.SourceLimit))
	for {
		token, err := decoder.Token()
		if err != nil {
			return sdk.Inspection{}, err
		}
		start, ok := token.(xml.StartElement)
		if ok && start.Name.Local == "svg" {
			if err := decoder.DecodeElement(&metadata, &start); err != nil {
				return sdk.Inspection{}, err
			}
			break
		}
	}
	result := sdk.Inspection{Title: strings.TrimSpace(metadata.Title), Width: svgSize(metadata.Width), Height: svgSize(metadata.Height)}
	if result.Width == 0 || result.Height == 0 {
		extent := strings.FieldsFunc(metadata.ViewBox, func(char rune) bool { return char == ',' || unicode.IsSpace(char) })
		if len(extent) == 4 {
			result.Width, result.Height = svgSize(extent[2]), svgSize(extent[3])
		}
	}
	return result, ctx.Err()
}

func svgSize(value string) int {
	dimension, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "px"), 64)
	if dimension <= 0 || dimension > 1_000_000 {
		return 0
	}
	return int(dimension + 0.5)
}
