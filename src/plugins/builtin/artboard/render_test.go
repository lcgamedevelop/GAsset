package artboard

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"golang.org/x/image/font/gofont/goregular"
)

func TestCommittedArtboards(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	files, err := filepath.Glob(filepath.Join(root, "docs/current/design/*.uipreview"))
	if err != nil || len(files) == 0 {
		t.Fatalf("artboards unavailable: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			canvas, err := Parse(bytes.NewReader(body))
			if err != nil || len(canvas.Screens) == 0 {
				t.Fatalf("cannot read artboard: %v", err)
			}
			for _, dark := range []bool{false, true} {
				svg, err := Compile(t.Context(), documents.CompileInput{Body: string(body), CompileOptions: documents.CompileOptions{Dark: dark, AllScreens: true}})
				if err != nil {
					t.Fatal(err)
				}
				decoder := xml.NewDecoder(strings.NewReader(svg.Body))
				for {
					_, err := decoder.Token()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, screen := range canvas.Screens {
				for _, layer := range screen.Layers {
					if layer.Kind == "icon" {
						var glyph strings.Builder
						if !drawIcon(&glyph, layer) || glyph.Len() == 0 {
							t.Errorf("missing artboard icon %s", layer.Icon)
						}
					}
				}
			}
		})
	}
}

func TestTextLayersCenterVisibleLinesInTheirRectangles(t *testing.T) {
	const source = `preview 1
screen layout "Text placement" size=240x220 at=0,0
  text single rect=10,10,200,60 value="Apply" fontSize=20 alignment=center
  text lines rect=10,80,200,68 value="First\n\nThird" fontSize=20 alignment=right
  text tight rect=10,160,200,18 value="Visible\nClipped" fontSize=20
`
	result, err := Compile(t.Context(), documents.CompileInput{Body: source})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ position, content string }{
		{`x="110" y="40" text-anchor="middle"`, "Apply"},
		{`x="210" y="90" text-anchor="end"`, "First"},
		{`x="210" y="114" text-anchor="end"`, ""},
		{`x="210" y="138" text-anchor="end"`, "Third"},
		{`x="10" y="169" text-anchor="start"`, "Visible"},
	}
	var text struct {
		Lines []string `xml:"g>g>text"`
	}
	if err := xml.Unmarshal([]byte(result.Body), &text); err != nil {
		t.Fatal(err)
	}
	if len(text.Lines) != len(want) {
		t.Fatalf("got %q, want %d visible lines", text.Lines, len(want))
	}
	for i, line := range want {
		if text.Lines[i] != line.content ||
			!strings.Contains(result.Body, line.position+` alignment-baseline="central"`) {
			t.Fatalf("wrong text block geometry or line order: %s", result.Body)
		}
	}
}

func TestMountedFontUsesTheTextRectangleCenter(t *testing.T) {
	const source = `preview 1
screen layout "Mounted font" size=240x200 at=0,0
  text short rect=20,10,200,40 value="Apply" font="fixture.ttf" fontSize=20
  text tall rect=20,10,200,100 value="Apply" font="fixture.ttf" fontSize=20
  text fallback rect=20,110,200,60 value="中" font="fixture.ttf" fontSize=20
`
	result, err := Compile(t.Context(), documents.CompileInput{Body: source,
		ReadAsset: func(context.Context, string, string, int) ([]byte, error) { return goregular.TTF, nil }})
	if err != nil {
		t.Fatal(err)
	}
	var drawing struct {
		Paths []struct {
			Data string `xml:"d,attr"`
		} `xml:"g>g>path"`
	}
	if err := xml.Unmarshal([]byte(result.Body), &drawing); err != nil || len(drawing.Paths) != 2 {
		t.Fatalf("expected two outlined labels: %+v, %v", drawing, err)
	}
	var points [2][2]float64
	for i, path := range drawing.Paths {
		if _, err := fmt.Sscanf(path.Data, "M%f %f", &points[i][0], &points[i][1]); err != nil {
			t.Fatal(err)
		}
	}
	if points[0][0] != points[1][0] || points[1][1]-points[0][1] != 30 {
		t.Fatalf("mounted font did not move with the rectangle center: %v", points)
	}
	if !strings.Contains(result.Body, `x="20" y="140" text-anchor="start" alignment-baseline="central"`) ||
		!strings.Contains(result.Body, `>中</text>`) {
		t.Fatalf("missing glyph did not fall back at the rectangle center: %s", result.Body)
	}
}

func TestTextLinesFitAtAnExactFractionalHeight(t *testing.T) {
	const source = `preview 1
screen layout "Fractional text height" size=240x90 at=0,0
  text label rect=10,10,100,27.06 value="First\nSecond" fontSize=12.3
`
	result, err := Compile(t.Context(), documents.CompileInput{Body: source})
	if err != nil || !strings.Contains(result.Body, ">Second</text>") {
		t.Fatalf("two lines fit in the rectangle: %v, %s", err, result.Body)
	}
}

func TestRenderMountedImageAndCheckDependency(t *testing.T) {
	base := t.TempDir()
	imageMount := library.Root{ID: "img", Path: base}
	sourceMount := library.Root{ID: "source", Path: t.TempDir()}
	picture, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs/current/design/icons/preview.png"))
	if err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(base, "old picture.png")
	if err := os.WriteFile(imagePath, picture, 0o600); err != nil {
		t.Fatal(err)
	}
	source := `preview 1
screen test "Artboard screenshot" size=240x120 at=0,0
  rect bg rect=0,0,240,120 fill=role:surface
  image sample rect=0,0,180,120 src="old picture.png" root="img" fit=cover
  text title rect=0,0,100,50 value="<script>&" fontSize=12 color=#123456
`
	compilers := documents.Compilers{"uipreview": Compile}
	workspace := library.Workspace{Roots: []library.Root{sourceMount, imageMount}}
	rendered, dependencies, err := compilers.Prepare(t.Context(), "uipreview", []byte(source), workspace, sourceMount, documents.CompileOptions{Dark: true})
	if err != nil || rendered.Kind != "svg" || len(dependencies) != 1 {
		t.Fatalf("compile UI Preview: kind=%s dependencies=%d error=%v", rendered.Kind, len(dependencies), err)
	}
	for _, needle := range []string{"#202020", "data:image/png;base64,", "xMidYMid slice", "&lt;script&gt;&amp;"} {
		if !strings.Contains(rendered.Body, needle) {
			t.Fatalf("compiled artboard missing %q", needle)
		}
	}
	if !dependencies[0].Current(t.Context()) {
		t.Fatal("new dependency is not current")
	}
	if err := os.WriteFile(imagePath, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if dependencies[0].Current(t.Context()) {
		t.Fatal("stale dependency is still current")
	}
}

func TestInvalidOldArtboardReportsLine(t *testing.T) {
	body := "preview 1\nscreen test \"Title\" size=10x10 at=0,0\n  image unsafe rect=0,0,5,5 src=\"../outside.png\"\n"
	_, err := Parse(strings.NewReader(body))
	if problem, ok := err.(Diagnostic); !ok || problem.Line != 3 || problem.Column < 1 {
		t.Fatalf("invalid asset should have a line and column diagnostic: %v", err)
	}
}

func TestRenderCustomPaletteRolesAndLiteralColors(t *testing.T) {
	const source = `preview 1
screen sample "Sample artboard" size=160x80 at=0,0
  rect background rect=0,0,160,80 fill=role:surface
  rect logo rect=8,8,20,20 fill=#314159
`
	palette := preferences.DefaultPalette(false)
	palette.ID = "user.ocean"
	palette.Colors[preferences.PaletteSurface] = 0xe2f0f8
	compile := func(palette preferences.Palette) documents.CompileResult {
		t.Helper()
		result, err := Compile(t.Context(), documents.CompileInput{Body: source,
			CompileOptions: documents.CompileOptions{Palette: palette}})
		if err != nil {
			t.Fatal(err)
		}
		if result.Palette == nil || result.Palette.ID != palette.ID || result.Palette.Mode != palette.Mode ||
			!strings.Contains(result.Body, `fill="#314159"`) {
			t.Fatalf("wrong artboard palette or literal fill: %+v", result)
		}
		return result
	}
	first := compile(palette)
	palette.Colors[preferences.PaletteSurface] = 0xe9f8ee
	second := compile(palette)
	if !strings.Contains(first.Body, `fill="#e2f0f8"`) || !strings.Contains(second.Body, `fill="#e9f8ee"`) ||
		first.Palette.Revision == second.Palette.Revision {
		t.Fatalf("artboard role fill and palette revision did not follow the selected colors: %+v / %+v", first, second)
	}
}
