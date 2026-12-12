package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestBuiltInPluginNamesFollowDesktopLocale(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	packages := providers.Packages()
	for _, locale := range []struct {
		tag          string
		sidebar      [5]string
		settingsOnly []string
	}{
		{"en", [5]string{"Files", "UI Preview", "Class Diagrams", "Mind Maps", "Version Control"},
			[]string{"Common Thumbnails", "DCC File Types", "Unity"}},
		{"zh-Hans", [5]string{"文件", "效果图", "类图", "脑图", "版本控制"},
			[]string{"通用缩略图", "DCC 文件类型", "Unity"}},
	} {
		t.Run(locale.tag, func(t *testing.T) {
			d := &Desktop{
				providers: providers, session: &library.Session{Context: t.Context()},
				sidebarWidth: 275, sidebarShare: 46,
				pluginUI: pluginState{packages: packages, settings: settingsState{
					page: "plugin_overview", values: preferences.DefaultDesktop(),
					collapsed: map[string]bool{"basic": true, "resources": true, "connections": true, "documents": true, "maintenance": true},
				}},
			}
			tester := ui.NewTester(d.view, 1100, 850)
			tester.SetLocale(locale.tag)
			for _, name := range locale.sidebar {
				if button, ok := tester.AccessByRole(ui.RoleButton, name); !ok || button.Offscreen {
					t.Errorf("sidebar is missing %q", name)
				}
			}
			d.pluginUI.show = true
			tester.Frame()
			for _, name := range append(locale.sidebar[:], locale.settingsOnly...) {
				if label, ok := tester.AccessByRole(ui.RoleText, name); !ok || label.Offscreen {
					t.Errorf("installed plugin list is missing %q", name)
				}
			}
		})
	}
}

func TestExternalPluginNameUsesManifest(t *testing.T) {
	provider := plugins.Package{Manifest: sdk.Manifest{ID: "artboards", Name: "Custom Canvas"}}
	if got := settingsPluginTitle("zh-Hans", provider); got != provider.Name {
		t.Errorf("external package name = %q, want %q", got, provider.Name)
	}
}
