package artboard

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"golang.org/x/image/font/gofont/goregular"
)

func TestNineSliceKeepsCornerGeometryAndReusesTheBitmap(t *testing.T) {
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewNRGBA(image.Rect(0, 0, 12, 10))); err != nil {
		t.Fatal(err)
	}
	const source = `preview 1
screen layout "Sliced images" size=240x120 at=0,0
  image panel rect=10,15,80,60 src="panel.png" slice=3,2,4,3 sliceScale=2 tint=#FF804060
  image narrow rect=110,10,7,5 src="panel.png" slice=3,2,4,3 sliceScale=2
`
	reads := 0
	result, err := Compile(t.Context(), documents.CompileInput{Body: source,
		ReadAsset: func(_ context.Context, _, path string, _ int) ([]byte, error) {
			reads++
			if path != "panel.png" {
				t.Fatalf("unexpected asset path %q", path)
			}
			return bitmap.Bytes(), nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || strings.Count(result.Body, "data:image/png;base64,") != 1 ||
		strings.Count(result.Body, `<use href="#bitmap-0"/>`) != 13 {
		t.Fatalf("expected one shared asset and thirteen visible tiles: %s", result.Body)
	}
	for _, fragment := range []string{
		`x="10" y="15" width="6" height="4" viewBox="0 0 3 2"`,
		`x="16" y="19" width="66" height="50" viewBox="3 2 5 5"`,
		`x="82" y="69" width="8" height="6" viewBox="8 7 4 3"`,
		`x="110" y="10" width="3" height="2" viewBox="0 0 3 2"`,
		`<feFuncA type="linear" slope="0.3764705882352941"`,
	} {
		if !strings.Contains(result.Body, fragment) {
			t.Errorf("missing %s from rendered SVG", fragment)
		}
	}
}

func TestRejectInvalidSliceAttributes(t *testing.T) {
	const source = "preview 1\nscreen test \"Test\" size=20x20 at=0,0\n" +
		"  image panel rect=0,0,20,20 src=\"panel.png\" "
	for _, value := range []string{"sliceScale=2", "slice=1,2,3", "slice=-1,2,3,4",
		"slice=0,0,0,0", "slice=2.5,1,1,1", "slice=1,1,1,1 fit=cover", "slice=1,1,1,1 sliceScale=0", "tint=role:text"} {
		if _, err := Parse(strings.NewReader(source + value)); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}

func TestBrowserRendersSharedImagesWithFittingAndTint(t *testing.T) {
	if _, err := assets.Read("rendering/thumbnail.js"); err != nil {
		t.Skip("build the offline renderer before renderer acceptance")
	}
	picture := image.NewNRGBA(image.Rect(0, 0, 12, 12))
	for y := range 12 {
		for x := range 12 {
			fill := color.NRGBA{G: 255, A: 255}
			if y < 3 && x < 3 {
				fill = color.NRGBA{R: 255, A: 255}
			}
			if y < 3 && x >= 9 {
				fill = color.NRGBA{B: 255, A: 255}
			}
			picture.SetNRGBA(x, y, fill)
		}
	}
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, picture); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	const source = `preview 1
screen fitting "Image fitting" size=64x64 at=64,0
  image contained rect=2,4,44,16 src="panel.png"
  image covered rect=2,24,44,16 src="panel.png" fit=cover
  image stretched rect=2,44,44,16 src="panel.png" fit=stretch
screen thumbnail "Sliced image" size=64x64 at=0,0
  image panel rect=4,4,56,56 src="panel.png" slice=3,3,3,3 sliceScale=2 tint=#80FFFF
`
	result, err := Compile(ctx, documents.CompileInput{Body: source, CompileOptions: documents.CompileOptions{AllScreens: true},
		ReadAsset: func(context.Context, string, string, int) ([]byte, error) { return bitmap.Bytes(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(result.Body, "data:image/png;base64,") != 1 || strings.Count(result.Body, `<use href="#bitmap-0"/>`) != 12 {
		t.Fatal("both screens must reference one embedded bitmap")
	}
	renderer := rendering.New(t.Context())
	defer renderer.Close()
	raster, err := renderer.Render(ctx, rendering.Source{Kind: "svg", Body: result.Body, CoverBackground: "#fff"}, 128)
	if err != nil {
		t.Fatal(err)
	}
	pngImage, err := png.Decode(bytes.NewReader(raster))
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range []struct {
		x, y int
		want color.NRGBA
	}{
		{6, 6, color.NRGBA{R: 128, A: 255}},
		{57, 6, color.NRGBA{B: 255, A: 255}},
		{14, 14, color.NRGBA{G: 255, A: 255}},
		{68, 11, color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		{88, 11, color.NRGBA{G: 255, A: 255}},
		{70, 21, color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		{70, 30, color.NRGBA{G: 255, A: 255}},
		{70, 45, color.NRGBA{R: 255, A: 255}},
		{106, 53, color.NRGBA{G: 255, A: 255}},
	} {
		got := color.NRGBAModel.Convert(pngImage.At(point.x, point.y)).(color.NRGBA)
		closeChannel := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 1 }
		if !closeChannel(got.R, point.want.R) || !closeChannel(got.G, point.want.G) ||
			!closeChannel(got.B, point.want.B) || got.A != point.want.A {
			t.Errorf("pixel (%d,%d) = %v, want %v", point.x, point.y, got, point.want)
		}
	}
}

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
