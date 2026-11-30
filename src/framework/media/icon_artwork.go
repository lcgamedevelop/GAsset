package media

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
)

const IconByteLimit = 4 << 20
const iconSideLimit = 2048

type IconArtwork struct {
	SVG    *ui.SVG
	Bitmap *ui.Bitmap
}

func ParseIconArtwork(filename string, data []byte) (IconArtwork, error) {
	if len(data) > IconByteLimit {
		return IconArtwork{}, errors.New("icon exceeds its byte budget")
	}
	if strings.EqualFold(filepath.Ext(filename), ".svg") {
		if err := validateIconSVG(data); err != nil {
			return IconArtwork{}, err
		}
		art, err := ui.ParseSVG(data)
		if err != nil {
			return IconArtwork{}, err
		}
		width, height := art.Size()
		if width <= 0 || height <= 0 || math.IsNaN(float64(width)) || math.IsNaN(float64(height)) ||
			math.IsInf(float64(width), 0) || math.IsInf(float64(height), 0) {
			return IconArtwork{}, errors.New("icon SVG requires finite positive dimensions")
		}
		return IconArtwork{SVG: art}, nil
	}
	config, format, err := Dimensions(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" {
		return IconArtwork{}, errors.New("choose an SVG, PNG, or JPEG image")
	}
	if config.Width > iconSideLimit || config.Height > iconSideLimit {
		return IconArtwork{}, errors.New("icon dimensions must fit within 2048 pixels")
	}
	preview, err := Thumbnail(data, 128)
	if err != nil {
		return IconArtwork{}, err
	}
	raster, err := png.Decode(bytes.NewReader(preview))
	if err != nil {
		return IconArtwork{}, err
	}
	return IconArtwork{Bitmap: ui.NewBitmap(raster)}, nil
}

func validateIconSVG(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	depth, elements := 0, 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if depth != 0 || elements == 0 {
				return errors.New("invalid SVG document")
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch item := token.(type) {
		case xml.Directive:
			return errors.New("SVG directives are unsupported")
		case xml.ProcInst:
			if item.Target != "xml" {
				return errors.New("SVG external styles are unsupported")
			}
		case xml.StartElement:
			elements++
			if depth == 0 && (elements != 1 || item.Name.Local != "svg") {
				return errors.New("invalid SVG root")
			}
			depth++
			if depth > 32 || elements > 4096 {
				return errors.New("SVG icon exceeds its element budget")
			}
			switch item.Name.Local {
			case "svg", "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
				"defs", "linearGradient", "radialGradient", "stop", "title", "desc", "clipPath":
			default:
				return fmt.Errorf("unsupported SVG icon element %s", item.Name.Local)
			}
			for _, attr := range item.Attr {
				name, value := strings.ToLower(attr.Name.Local), strings.ToLower(strings.TrimSpace(attr.Value))
				if strings.HasPrefix(name, "on") || name == "href" && !strings.HasPrefix(value, "#") ||
					strings.Contains(value, "url(") && !strings.HasPrefix(value, "url(#") {
					return errors.New("unsupported SVG icon reference")
				}
			}
		case xml.EndElement:
			depth--
		}
	}
}
