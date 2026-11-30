package artboard

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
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
				svg, err := Compile(t.Context(), documents.CompileInput{Body: string(body), CompileOptions: documents.CompileOptions{Dark: dark}})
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
