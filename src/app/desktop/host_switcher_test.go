package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func TestHostSwitcherShowsPublishedHostAndReturnsToEmptyLocal(t *testing.T) {
	first := remote.Profile{ID: "design", Name: "Design Server"}
	second := remote.Profile{ID: "archive", Name: "Production Asset Archive Server"}
	d := &Desktop{preview: previewState{bridge: &documents.Bridge{}}, remote: remoteState{
		profiles: []remote.Profile{first, second},
		views: map[string]remoteBrowser{
			"design":  {profile: first},
			"archive": {profile: second},
		},
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Spacer(c)
			ui.Row(c).Width(100).Height(30).Children(func() {
				d.hostSwitcher(c)
			})
		})
	}, 320, 190)
	tester.SetLocale("en")
	verify := func(name string, local bool) {
		t.Helper()
		tester.Frame()
		button, found := tester.AccessByRole(ui.RoleMenuButton, name)
		if !found || !button.Focusable || button.Bounds.W != sidebarButtonSize {
			t.Fatalf("missing host switcher for %q: %+v", name, button)
		}
		if err := tester.Click(name); err != nil {
			t.Fatal(err)
		}
		item, found := tester.AccessByRole(ui.RoleMenuItemCheckBox, "Local")
		if !found || item.Checked != local || item.Disabled {
			t.Fatalf("unexpected Local item for %q: %+v", name, item)
		}
		for _, profile := range []remote.Profile{first, second} {
			row, found := tester.AccessByRole(ui.RoleMenuItem, profile.Name)
			if !found || strings.Contains(row.Description, "Current") != (profile.Name == name) {
				t.Fatalf("unexpected host submenu for %q while using %q: %+v", profile.Name, name, row)
			}
		}
	}

	verify("Local", true)
	tester.CloseMenu()
	d.activateRemote("design")
	verify(first.Name, false)
	tester.CloseMenu()
	d.activateRemote("archive")
	verify(second.Name, false)
	if err := tester.ChooseMenuItem("Local"); err != nil {
		t.Fatal(err)
	}
	if d.remote.active != "" {
		t.Fatal("the Local item did not return to this computer")
	}
	verify("Local", true)
}

func TestHostSwitcherGroupsWorkspacesUnderLocal(t *testing.T) {
	server := remote.Profile{ID: "server", Name: "Resource Server"}
	desktop := &Desktop{
		settings: library.Settings{Active: "studio", Workspaces: []library.Workspace{
			{ID: "studio", Name: "Studio"}, {ID: "assets", Name: "Assets"},
		}},
		preview: previewState{bridge: &documents.Bridge{}},
		remote: remoteState{active: server.ID, profiles: []remote.Profile{server},
			views: map[string]remoteBrowser{server.ID: {profile: server}}},
	}
	tester := ui.NewTester(func(c *ui.Context) { desktop.hostSwitcher(c) }, 420, 240)
	tester.SetLocale("en")
	if err := tester.Click(server.Name); err != nil {
		t.Fatal(err)
	}
	var localEntries int
	for _, item := range tester.Menu() {
		switch item {
		case "Local":
			localEntries++
		case "Local Workspaces":
			t.Fatal("the menu still has a second Local entry")
		}
	}
	if localEntries != 1 {
		t.Fatalf("expected one Local entry, got %v", tester.Menu())
	}
	if err := tester.ChooseMenuItem("Local", "Studio"); err != nil {
		t.Fatal(err)
	}
	if desktop.remote.active != "" {
		t.Fatal("choosing the local workspace did not restore the local host")
	}
	if err := tester.Click("Local"); err != nil {
		t.Fatal(err)
	}
	if item, ok := tester.AccessByRole(ui.RoleMenuItem, "Local"); !ok || !strings.Contains(item.Description, "Current") {
		t.Fatalf("the Local group does not mark the selected host: %+v", item)
	}
}

func TestSidebarFooterKeepsHostControlsAtTheLeadingEdge(t *testing.T) {
	longName := strings.Repeat("Long asset server name ", 4)
	desktop := &Desktop{remote: remoteState{views: map[string]remoteBrowser{
		"short": {profile: remote.Profile{Name: "Lab"}},
		"long":  {profile: remote.Profile{Name: longName}},
	}}}
	width := float32(300)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(width).Children(func() {
			desktop.sidebarFooter(c, sidebarLayout{width: width, normalWidth: width})
		})
	}, 350, 120)
	tester.SetLocale("en")
	bounds := func(role ui.Role, label string) ui.Rect {
		t.Helper()
		item, ok := tester.AccessByRole(role, label)
		if !ok || item.Offscreen {
			t.Fatalf("missing footer control %q", label)
		}
		return item.Bounds
	}
	settings := bounds(ui.RoleButton, "Settings")
	terminal := bounds(ui.RoleButton, "Show Terminal")
	local := bounds(ui.RoleMenuButton, "Local")
	if local.W != sidebarButtonSize {
		t.Fatalf("the Local footer should show only the monitor: %v", local)
	}
	if settings.X != sidebarPadding || terminal.X < settings.X+settings.W || local.X < terminal.X+terminal.W ||
		local.X+local.W >= width-32 {
		t.Fatalf("footer does not form a compact leading group: %v, %v, %v", settings, terminal, local)
	}
	for _, fixture := range []struct{ id, label string }{{"short", "Lab"}, {"long", longName}} {
		desktop.remote.active = fixture.id
		tester.Frame()
		host := bounds(ui.RoleMenuButton, fixture.label)
		if bounds(ui.RoleButton, "Settings") != settings || bounds(ui.RoleButton, "Show Terminal") != terminal ||
			host != local || host.X+host.W > width-sidebarPadding {
			t.Fatalf("switching to %q moved the footer or exceeded its width: %v", fixture.id, host)
		}
	}
}
