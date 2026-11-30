package desktop

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestApplicationIconRolesHaveArtworkAndThemeAccents(t *testing.T) {
	registered := make(map[string]bool)
	for _, group := range preferences.IconGroups() {
		for _, role := range group.Roles {
			registered[role] = true
			style, found := applicationIconStyles[role]
			if !found || style.glyph == nil {
				t.Errorf("%s has no default artwork", role)
			}
			for _, rgb := range []uint32{style.accent.light, style.accent.dark} {
				ink := paletteColor(rgb)
				if ink.R == ink.G && ink.G == ink.B {
					t.Errorf("%s has a neutral accent (%06x)", role, rgb)
				}
			}
		}
	}
	for _, layout := range explorerLayouts {
		if !registered[layout.role] {
			t.Errorf("Files layout %s is missing its registered icon role %q", layout.id, layout.role)
		}
	}
}

func TestSettingsApplicationIconMatchesPreviewAndRestoresItsColor(t *testing.T) {
	for _, mode := range []struct {
		name string
		dark bool
		ink  uint32
	}{{"Light", false, 0x79521a}, {"Dark", true, 0xe6b76b}} {
		t.Run(mode.name, func(t *testing.T) {
			profile := t.TempDir()
			store := preferences.OpenIcons(profile)
			d := &Desktop{runtime: &host.Runtime{Icons: store}}
			tester := ui.NewTesterWith(func(c *ui.Context) {
				d.settingsNavigationRow(c.Key("normal"), "Navigation", "shortcuts", false)
				d.settingsNavigationRow(c.Key("selected"), "Selected navigation", "shortcuts", true)
				d.settingsNavigationRow(c.Key("disabled"), "Disabled navigation", "shortcuts", false).Disabled(true)
				layout := newSettingsRecordLayout(c, 640, nil, settingsActionColumn{width: settingsResetSize},
					settingsButtonColumn(c, nil, "Replace"))
				d.iconSettingsRow(c.Key("settings-preview"), "settings.shortcuts", layout)
			}, 640, 230, ui.TesterOptions{Dark: mode.dark})
			tester.SetLocale("en")
			navigation := func(label string) image.Rectangle {
				t.Helper()
				row, ok := tester.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("missing navigation row %q", label)
				}
				x, y := int(row.Bounds.X)+10, int(row.Bounds.Y)
				return image.Rect(x, y, x+16, y+32)
			}
			preview := func() image.Rectangle {
				t.Helper()
				label, ok := tester.Find("Keyboard shortcuts")
				if !ok {
					t.Fatal("missing default preview label")
				}
				x, y := int(label.X), int(label.Y)
				return image.Rect(x-34, y-3, x-5, y+33)
			}
			check := func(ink ui.Color) {
				t.Helper()
				frame := tester.Image()
				for _, area := range []image.Rectangle{navigation("Navigation"), navigation("Selected navigation"), preview()} {
					if !hasPluginIconInk(frame, area, ink) {
						t.Errorf("missing matching icon accent in %v for %s", area, mode.name)
					}
				}
				if hasPluginIconInk(frame, navigation("Disabled navigation"), ink) {
					t.Fatal("disabled navigation kept the full icon accent")
				}
			}
			check(paletteColor(mode.ink))
			row := navigation("Navigation")
			tester.Move(float32(row.Min.X+8), float32(row.Min.Y+16))
			check(paletteColor(mode.ink))
			source := filepath.Join(profile, "pink.svg")
			const artwork = `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9" fill="#e82984"/></svg>`
			if err := os.WriteFile(source, []byte(artwork), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Set(t.Context(), "settings.shortcuts", source); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			check(paletteColor(0xe82984))
			if _, err := store.Set(t.Context(), "settings.shortcuts", ""); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			check(paletteColor(mode.ink))
		})
	}
}

func TestCustomSVGIconPreservesArtworkColors(t *testing.T) {
	profile := t.TempDir()
	source := filepath.Join(profile, "fixture.svg")
	const fixture = `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="10" fill="#e82984"/></svg>`
	if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	store := preferences.OpenIcons(profile)
	if _, err := store.Set(t.Context(), "folder", source); err != nil {
		t.Fatal(err)
	}
	store = preferences.OpenIcons(profile)
	tester := ui.NewTester(func(c *ui.Context) {
		drawApplicationIcon(c, store, "folder", nil, 24).Label("Folder icon")
	}, 42, 42)
	bounds, ok := tester.Find("Folder icon")
	if !ok {
		t.Fatal("custom SVG icon was not rendered")
	}
	px := tester.Image().RGBAAt(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2))
	if expected := (color.RGBA{0xe8, 0x29, 0x84, 0xff}); px != expected {
		t.Fatalf("SVG artwork center has color %v, want %v", px, expected)
	}
	t.Logf("reloaded folder icon center RGB = %02x%02x%02x", px.R, px.G, px.B)
}
