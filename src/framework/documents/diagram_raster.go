package documents

import "math"

// DiagramRaster defines the base image used by export and viewport coordinates.
type DiagramRaster struct {
	Scale     float64 `json:"scale"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	MaxSide   int     `json:"maxSide"`
	MaxPixels int     `json:"maxPixels"`
}

func DiagramRasterFor(scene Scene) DiagramRaster {
	const maxSide = 4096
	const maxPixels = 4_194_302
	// Round the SVG bounds into base pixels before applying the export scale.
	baseWidth, baseHeight := max(1, math.Ceil(scene.Width)), max(1, math.Ceil(scene.Height))
	scale := min(2, maxSide/max(baseWidth, baseHeight), math.Sqrt(maxPixels/baseWidth/baseHeight))
	dimensions := func() (int, int) {
		return min(maxSide, int(math.Ceil(baseWidth*scale))), min(maxSide, int(math.Ceil(baseHeight*scale)))
	}
	width, height := dimensions()
	for range 8 {
		pixels := width * height
		if pixels <= maxPixels {
			break
		}
		scale *= math.Sqrt(float64(maxPixels)/float64(pixels)) * 0.999999
		width, height = dimensions()
	}
	if width*height > maxPixels {
		width, height = max(1, int(baseWidth*scale)), max(1, int(baseHeight*scale))
	}
	return DiagramRaster{
		Scale: scale, Width: width, Height: height, MaxSide: maxSide, MaxPixels: maxPixels,
	}
}
