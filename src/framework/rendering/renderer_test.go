package rendering

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/assets"
)

func TestConfiguredRenderingBrowser(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GASSET_RENDER_BROWSER", executable)
	if browser, err := browserPath(); err != nil || browser != executable {
		t.Fatalf("browserPath() = %q, %v, want %q", browser, err, executable)
	}
	t.Setenv("GASSET_RENDER_BROWSER", "chrome-headless-shell")
	if _, err := browserPath(); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative browser path returned %v", err)
	}
	t.Setenv("GASSET_RENDER_BROWSER", filepath.Join(t.TempDir(), "missing-browser"))
	if _, err := browserPath(); err == nil || !strings.Contains(err.Error(), "GASSET_RENDER_BROWSER") {
		t.Fatalf("missing configured browser returned %v", err)
	}
}

func TestDocumentThumbnailUsesRealContent(t *testing.T) {
	if _, err := assets.Read("rendering/thumbnail.js"); err != nil {
		t.Skip("build the offline renderer before renderer acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	renderer := New(t.Context())
	defer renderer.Close()
	const classBody = "classDiagram\n class Asset\n class Preview\n Asset --> Preview"
	for _, sample := range []struct {
		source Source
		fills  [][3]uint32
	}{
		{source: Source{Kind: "svg", Body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 40"><rect width="80" height="40" fill="#df2639"/><text x="40" y="24" text-anchor="middle" fill="white">Asset</text></svg>`}},
		{source: Source{Kind: "mermaid", Body: classBody}, fills: [][3]uint32{{253, 244, 255}, {240, 253, 250}}},
		{source: Source{Kind: "mermaid", Body: "---\nconfig:\n  theme: forest\n  look: classic\n---\n" + classBody}, fills: [][3]uint32{{205, 228, 152}}},
		{source: Source{Kind: "mermaid", Body: "mindmap\n  Assets\n    Images\n    Documents"}},
		{source: Source{Kind: "mermaid", Body: "mindmap\n  Assets 素材\n    プレビュー\n    한국어"}},
	} {
		data, err := renderer.Render(ctx, sample.source, 128)
		if err != nil {
			t.Fatalf("%s: %v", sample.source.Kind, err)
		}
		image, err := png.Decode(bytes.NewReader(data))
		if err != nil || image.Bounds().Dx() != 128 || image.Bounds().Dy() != 128 {
			t.Fatalf("invalid raster %v", err)
		}
		nonwhite := 0
		colors := make(map[[3]uint32]int)
		for y := 0; y < 128; y++ {
			for x := 0; x < 128; x++ {
				r, g, b, a := image.At(x, y).RGBA()
				if a > 0 && (r < 60000 || g < 60000 || b < 60000) {
					nonwhite++
				}
				colors[[3]uint32{r >> 8, g >> 8, b >> 8}]++
			}
		}
		if nonwhite < 20 {
			t.Fatalf("%s thumbnail is blank", sample.source.Kind)
		}
		for _, fill := range sample.fills {
			if colors[fill] < 10 {
				t.Fatalf("%s thumbnail lacks class fill %v", sample.source.Kind, fill)
			}
		}
	}
	cover, err := renderer.Render(ctx, Source{
		Kind: "svg", CoverBackground: "#202020",
		Body: `<!-- cover -->
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 40">
  <defs><rect id="shape" width="10" height="10" fill="red"/></defs>
  <use href="#shape"/>
  <rect x="10" y="10" width="20" height="10" fill="#df2639"/>
</svg>`,
	}, 128)
	if err != nil {
		t.Fatal(err)
	}
	image, err := png.Decode(bytes.NewReader(cover))
	if err != nil || image.Bounds().Dx() != 128 || image.Bounds().Dy() != 64 {
		t.Fatalf("expected a 2:1 document cover: %v", err)
	}
	for _, point := range []struct {
		x, y  int
		color [3]uint32
	}{
		{5, 5, [3]uint32{32, 32, 32}},
		{30, 24, [3]uint32{223, 38, 57}},
	} {
		r, g, b, a := image.At(point.x, point.y).RGBA()
		if rgb := [3]uint32{r >> 8, g >> 8, b >> 8}; rgb != point.color || a != 65535 {
			t.Fatalf("unexpected document cover pixel at %d,%d: %v, alpha %d", point.x, point.y, rgb, a)
		}
	}
	const emptySVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"/>`
	for _, invalid := range []string{"outside the graphic" + emptySVG, emptySVG + emptySVG} {
		_, err := renderer.Render(ctx, Source{Kind: "svg", Body: invalid}, 128)
		if err == nil || !strings.Contains(err.Error(), "no valid SVG root") {
			t.Fatalf("expected the renderer to reject multiple top-level nodes, got %v", err)
		}
	}
	renderer.generation.stop()
	recovery, stopRecovery := context.WithTimeout(t.Context(), 15*time.Second)
	defer stopRecovery()
	if _, err := renderer.Render(recovery, Source{Kind: "svg", Body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" fill="red"/></svg>`}, 128); err != nil {
		t.Fatalf("renderer did not recover after browser shutdown: %v", err)
	}
}

func TestMermaidValidationPreservesSourceLocation(t *testing.T) {
	if _, err := assets.Read("rendering/thumbnail.js"); err != nil {
		t.Skip("build the offline renderer before renderer acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	renderer := New(ctx)
	defer renderer.Close()
	for _, test := range []struct {
		name, kind, body string
		line, column     int
		message          string
	}{
		{"class", "class", "\ufeff---\r\ntitle: Class\r\n---\r\nclassDiagram\r\nclass Asset", 0, 0, ""},
		{"mind map", "mindmap", "mindmap\n  Assets\n    Images", 0, 0, ""},
		{"wrong kind", "class", "mindmap\n  Assets", 1, 1, "Expected one Mermaid classDiagram diagram"},
		{"YAML and CRLF", "class", "---\r\ntitle: Broken\r\n---\r\nclassDiagram\r\nclass [\r\nclass Target", 5, 7, "Unexpected"},
		{"comments and indentation", "class", "\n%% Header\nclassDiagram\nclass Asset\n\n%% Before error\n  class [", 7, 9, "Unexpected"},
		{"multiline directive", "class", "%%{init: {\n\"theme\": \"forest\"\n}}%%\nclassDiagram\nclass [", 5, 7, "Unexpected"},
		{"bad YAML", "class", "---\ntitle: [broken\n---\nclassDiagram\nclass Asset", 3, 1, "unexpected end"},
	} {
		t.Run(test.name, func(t *testing.T) {
			diagnostics, err := renderer.ValidateMermaid(ctx, test.kind, test.body)
			if err != nil {
				t.Fatal(err)
			}
			if test.line == 0 {
				if diagnostics == nil || len(diagnostics) != 0 {
					t.Fatalf("expected empty diagnostics, got %+v", diagnostics)
				}
				return
			}
			if len(diagnostics) != 1 {
				t.Fatalf("expected one diagnostic, got %+v", diagnostics)
			}
			issue := diagnostics[0]
			if issue.Line != test.line || issue.Column != test.column || issue.Severity != "error" || !strings.Contains(issue.Message, test.message) {
				t.Fatalf("got %+v, want %d:%d error containing %q", issue, test.line, test.column, test.message)
			}
		})
	}
}

func TestClassTitleFrameKeepsRetainedDefaultAndExplicitMargin(t *testing.T) {
	if _, err := assets.Read("rendering/thumbnail.js"); err != nil {
		t.Skip("build the offline renderer before renderer acceptance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	renderer := New(ctx)
	defer renderer.Close()

	const graph = "classDiagram\nclass Asset\nclass Preview\nAsset --> Preview"
	height := func(source string) float64 {
		t.Helper()
		body, err := json.Marshal(Source{Kind: "mermaid", Body: source})
		if err != nil {
			t.Fatal(err)
		}
		type thumbnailExtent struct {
			Height float64 `json:"height"`
		}
		extent, err := evaluate[thumbnailExtent](ctx, renderer, "renderThumbnail", string(body)+", 128")
		if err != nil {
			t.Fatal(err)
		}
		return extent.Height
	}
	graphHeight := height(graph)
	defaultHeight := height("---\ntitle: Assets\n---\n" + graph)
	explicitHeight := height("---\ntitle: Assets\nconfig:\n  state:\n    titleTopMargin: 75\n---\n" + graph)
	if graphHeight <= 0 || math.Abs(defaultHeight-graphHeight-48) > 0.01 {
		t.Fatalf("default class title must add 48 SVG units: graph %.3f, titled %.3f", graphHeight, defaultHeight)
	}
	if explicitHeight <= defaultHeight+20 {
		t.Fatalf("explicit title margin was not preserved: default %.3f, authored %.3f", defaultHeight, explicitHeight)
	}
}
