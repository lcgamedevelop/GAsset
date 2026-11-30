package builtin

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func inspect(ctx context.Context, provider string, request sdk.FileRequest) (sdk.Inspection, error) {
	var result sdk.Inspection
	if err := ctx.Err(); err != nil {
		return result, err
	}
	relative, err := filepath.Rel(request.Root, request.Path)
	if err != nil || !filepath.IsLocal(relative) {
		return result, errors.New("asset is outside the mounted root")
	}
	root, err := os.OpenRoot(request.Root)
	if err != nil {
		return result, err
	}
	defer root.Close()
	file, err := (library.Root{Path: request.Root}).OpenRegularFile(filepath.ToSlash(relative))
	if err != nil {
		return result, err
	}
	defer file.Close()
	switch provider {
	case "class-diagrams", "mind-maps":
		result.Detail = documents.Header(file)
		if result.Detail == "" {
			return result, errors.New("unrecognized Mermaid document")
		}
	case "artboards":
		if strings.EqualFold(filepath.Ext(relative), ".uipreview") {
			canvas, err := artboard.Parse(file)
			if err != nil {
				return result, err
			}
			if len(canvas.Screens) > 0 {
				screen := canvas.Screens[0]
				result.Title = screen.Name
				result.Width, result.Height = int(screen.Width+0.5), int(screen.Height+0.5)
			}
			return result, ctx.Err()
		}
		var metadata struct {
			Title   string `xml:"title"`
			Width   string `xml:"width,attr"`
			Height  string `xml:"height,attr"`
			ViewBox string `xml:"viewBox,attr"`
		}
		decoder := xml.NewDecoder(io.LimitReader(file, documents.SourceLimit))
		for {
			token, err := decoder.Token()
			if err != nil {
				return result, err
			}
			start, ok := token.(xml.StartElement)
			if ok && start.Name.Local == "svg" {
				if err := decoder.DecodeElement(&metadata, &start); err != nil {
					return result, err
				}
				break
			}
		}
		result.Title = strings.TrimSpace(metadata.Title)
		result.Width, result.Height = svgSize(metadata.Width), svgSize(metadata.Height)
		if result.Width == 0 || result.Height == 0 {
			extent := strings.FieldsFunc(metadata.ViewBox, func(char rune) bool { return char == ',' || unicode.IsSpace(char) })
			if len(extent) == 4 {
				result.Width, result.Height = svgSize(extent[2]), svgSize(extent[3])
			}
		}
	case "image-thumbnails":
		return imageMetadata(file)
	case "unity":
		for folder := filepath.Dir(relative); filepath.IsLocal(folder); folder = filepath.Dir(folder) {
			_, version := root.Stat(filepath.Join(folder, "ProjectSettings", "ProjectVersion.txt"))
			assets, hasAssets := root.Stat(filepath.Join(folder, "Assets"))
			if version == nil && hasAssets == nil && assets.IsDir() {
				result.Project = filepath.Base(filepath.Join(request.Root, folder))
				break
			}
			if folder == "." {
				break
			}
		}
	case "dcc":
		result.Detail = strings.ToUpper(strings.TrimPrefix(filepath.Ext(request.Path), "."))
	}
	if provider == "unity" || provider == "dcc" {
		for _, candidate := range []string{relative + ".preview.png", relative + ".preview.jpg"} {
			info, err := root.Stat(candidate)
			if err == nil && info.Mode().IsRegular() {
				result.Preview = &sdk.PreviewSource{Kind: "image", Path: filepath.ToSlash(candidate)}
				break
			}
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

func imageMetadata(file *os.File) (sdk.Inspection, error) {
	config, format, err := media.Dimensions(io.LimitReader(file, 8<<20))
	if err != nil {
		return sdk.Inspection{}, err
	}
	return sdk.Inspection{Detail: strings.ToUpper(format), Width: config.Width, Height: config.Height}, nil
}
