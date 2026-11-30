package documents

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPNGStripBoundaries(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	const width, height = 2115, stripRows + 13
	job, err := NewPNGJob(ctx, Scene{SVG: "<svg/>"}, width, height)
	if err != nil {
		t.Fatal(err)
	}
	defer job.Cancel()
	destination := filepath.Join(t.TempDir(), "tiles.png")
	written := make(chan error, 1)
	go func() { written <- job.Save(destination, false, nil, nil) }()
	for y := 0; y < height; y += stripRows {
		rows := min(stripRows, height-y)
		fill := []byte{12, byte(40 + y/stripRows), 120, 190}
		route := fmt.Sprintf("/strip?id=%s&y=%d", job.id, y)
		body := bytes.Repeat(fill, width*rows)
		if y == 0 {
			var compressed bytes.Buffer
			encoder := zlib.NewWriter(&compressed)
			if _, err := encoder.Write(body); err != nil {
				t.Fatal(err)
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}
			body = compressed.Bytes()
			route += "&encoding=deflate"
		}
		response := httptest.NewRecorder()
		job.acceptStrip(response, httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body)))
		if response.Code != http.StatusNoContent {
			t.Fatalf("strip %d: %s", y, response.Body.String())
		}
	}

	if err := <-written; err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoded, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != width || decoded.Bounds().Dy() != height {
		t.Fatalf("encoded bounds %v", decoded.Bounds())
	}
	for _, sample := range []struct {
		x, y int
		want color.NRGBA
	}{
		{width - 1, stripRows - 1, color.NRGBA{R: 12, G: 40, B: 120, A: 190}},
		{0, stripRows, color.NRGBA{R: 12, G: 41, B: 120, A: 190}},
		{width - 1, height - 1, color.NRGBA{R: 12, G: 41, B: 120, A: 190}},
	} {
		actual := color.NRGBAModel.Convert(decoded.At(sample.x, sample.y)).(color.NRGBA)
		if actual != sample.want {
			t.Errorf("pixel %d,%d is %v, want %v", sample.x, sample.y, actual, sample.want)
		}
	}
}

func TestCancelledPNGPreservesDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.png")
	before := []byte("existing file")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := NewPNGJob(t.Context(), Scene{SVG: "<svg/>"}, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	job.Cancel()
	if err := job.Save(path, true, nil, nil); err == nil {
		t.Fatal("cancelled export succeeded")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("destination changed: %q, %v", after, err)
	}
}
