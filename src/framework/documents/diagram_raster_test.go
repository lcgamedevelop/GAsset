package documents

import "testing"

func TestDiagramRasterRoundsBaseBeforeScaling(t *testing.T) {
	got := DiagramRasterFor(Scene{Width: 262.979, Height: 54})
	if got.Width != 526 || got.Height != 108 || got.Scale != 2 {
		t.Fatalf("unexpected 2x raster bounds: %+v", got)
	}
	limited := DiagramRasterFor(Scene{Width: 4094.34, Height: 4120.6})
	if limited.Width < 1 || limited.Height < 1 || limited.Width > limited.MaxSide || limited.Height > limited.MaxSide ||
		limited.Width*limited.Height > limited.MaxPixels || limited.Scale >= 2 {
		t.Fatalf("raster exceeds its size budget: %+v", limited)
	}
}
