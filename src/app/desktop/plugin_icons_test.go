package desktop

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestInstalledSettingsPluginIconsKeepTheirColors(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	packages := providers.Packages()
	colors := map[string]struct{ light, dark uint32 }{
		plugins.ExplorerID: {0x225e85, 0x8fc4eb},
		"class-diagrams":   {0x355c98, 0x9abcf2},
		"mind-maps":        {0x216959, 0x83cfb8},
		"artboards":        {0x925331, 0xe7aa82},
		"git":              {0xa84631, 0xef9b87},
		"image-thumbnails": {0x275f72, 0x87ced8},
		"production-media": {0x275f72, 0x87ced8},
		"dcc":              {0x79521a, 0xe6b76b},
		"unity":            {0x574187, 0xbdadf2},
	}
	for _, theme := range []struct {
		name string
		dark bool
	}{{"Light", false}, {"Dark", true}} {
		t.Run(theme.name, func(t *testing.T) {
			d := &Desktop{providers: providers, pluginUI: pluginState{
				show: true, packages: packages, settings: settingsState{page: "plugin_overview", values: preferences.DefaultDesktop(),
					collapsed: map[string]bool{"basic": true, "resources": true, "connections": true, "documents": true, "maintenance": true}},
			}}
			tester := ui.NewTesterWith(d.view, 1100, 850, ui.TesterOptions{Dark: theme.dark})
			tester.SetLocale("en")
			frame := tester.Image()
			for _, provider := range packages {
				pair, exists := colors[provider.ID]
				if !exists {
					t.Fatalf("no icon color specified for built-in plugin %s", provider.ID)
				}
				want := paletteColor(pair.light)
				if theme.dark {
					want = paletteColor(pair.dark)
				}
				label := settingsPluginTitle("en", provider)

				info, ok := tester.Find(provider.ID + " · " + provider.Version)
				if !ok {
					t.Fatalf("missing %s in the installed plugin list", label)
				}
				x, y := int(info.X)-24, int(info.Y)
				if !hasPluginIconInk(frame, image.Rect(x, y-24, x+16, y+12), want) {
					t.Errorf("the installed plugin list did not use the accent for %s", label)
				}
			}
		})
	}
}

func TestSidebarUsesPackageIconForExternalReplacement(t *testing.T) {
	stateDir := t.TempDir()
	providers, err := plugins.OpenHost(t.Context(), stateDir, "")
	if err != nil {
		t.Fatal(err)
	}
	packages := providers.Packages()
	for i := range packages {
		if packages[i].ID == "artboards" {
			packages[i].Builtin = false
		}
	}
	registry, err := json.Marshal(struct {
		Version  int               `json:"version"`
		Packages []plugins.Package `json:"packages"`
	}{1, packages})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "providers", "packages.json"), registry, 0o600); err != nil {
		t.Fatal(err)
	}
	providers, err = plugins.OpenHost(t.Context(), stateDir, "")
	if err != nil {
		t.Fatal(err)
	}
	d := &Desktop{providers: providers, session: &library.Session{Context: t.Context()}, sidebarCollapsed: true}
	tester := ui.NewTesterWith(d.view, 800, 560, ui.TesterOptions{Dark: true})
	tester.SetLocale("en")
	row, ok := tester.Find("UI Preview")
	if !ok || !hasPluginIconInk(tester.Image(),
		image.Rect(int(row.X), int(row.Y), int(row.X+row.W), int(row.Y+row.H)), paletteColor(0xbdadf2)) {
		t.Fatal("the sidebar did not use the package accent for an external UI Preview replacement")
	}
}

func hasPluginIconInk(frame *image.RGBA, area image.Rectangle, want ui.Color) bool {
	area = area.Intersect(frame.Bounds())
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			pixel := frame.RGBAAt(x, y)
			distance := math.Abs(float64(pixel.R)-float64(want.R)) +
				math.Abs(float64(pixel.G)-float64(want.G)) + math.Abs(float64(pixel.B)-float64(want.B))
			if distance <= 38 {
				return true
			}
		}
	}
	return false
}
