package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func consolidatedSettingsDesktop(t *testing.T) *Desktop {
	t.Helper()
	core, err := host.Open(t.Context(), t.TempDir(), "unused", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	profiles, err := remote.OpenProfiles(core.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	d := &Desktop{
		runtime: core, context: core.Context, stateDir: core.StateDir, store: core.Store,
		providers: core.Providers, settings: core.Store.Snapshot(),
		pluginUI: pluginState{show: true, packages: core.Providers.Packages(), settings: settingsState{page: "general", values: preferences.DefaultDesktop()}},
		remote:   remoteState{store: profiles},
	}
	d.initializePalettes()
	return d
}

func collapseSettingsExcept(d *Desktop, selected string) {
	d.pluginUI.settings.collapsed = make(map[string]bool)
	for _, group := range settingsGroups {
		d.pluginUI.settings.collapsed[group.id] = group.id != selected
	}
}

func TestConsolidatedSettingsInventoryAndNativePages(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	pages := 0
	seen := make(map[string]bool)
	for _, group := range settingsGroups {
		for _, page := range d.settingsPages(group) {
			if seen[page.id] {
				t.Fatalf("duplicate Settings page %q", page.id)
			}
			seen[page.id], pages = true, pages+1
		}
	}
	if len(settingsGroups) != 6 || pages != 19 || seen["localization"] || seen["plugin:git"] || seen["preview"] {
		t.Fatalf("unexpected Settings inventory: %v", seen)
	}
	for _, locale := range []string{"en", "zh-Hans"} {
		for _, group := range settingsGroups {
			collapseSettingsExcept(d, group.id)
			for _, page := range d.settingsPages(group) {
				t.Run(locale+"/"+page.id, func(t *testing.T) {
					d.selectSettingsPage(page.id)
					tester := ui.NewTesterWith(d.view, 1280, 850, ui.TesterOptions{Dark: true})
					tester.SetLocale(locale)
					if !tester.HasText(settingsLabelFor(locale, "settings.summary."+page.id)) {
						t.Fatal("page has no localized introduction")
					}
					if _, ok := tester.AccessByRole(ui.RoleHeading, d.currentSettingsPath(locale, page.id)); !ok {
						t.Fatal("page does not use its category path")
					}
					if page.id == "general" {
						if _, ok := tester.AccessByRole(ui.RoleMenuButton, "Default file layout"); ok {
							t.Fatal("file display remains in General")
						}
					}
					if directory := os.Getenv("GASSET_SETTINGS_EVIDENCE_DIR"); directory != "" {
						if err := os.MkdirAll(directory, 0o755); err != nil {
							t.Fatal(err)
						}
						file, err := os.Create(filepath.Join(directory, page.id+"-"+locale+".png"))
						if err != nil {
							t.Fatal(err)
						}
						encodeErr, closeErr := png.Encode(file, tester.Image()), file.Close()
						if encodeErr != nil || closeErr != nil {
							t.Fatalf("save screenshot: %v, %v", encodeErr, closeErr)
						}
					}
				})
			}
		}
	}
}

func TestConsolidatedHistoryKeepsIndependentDraftsAndExternalUpdates(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	d.pluginUI.settings.page = "history"
	collapseSettingsExcept(d, "documents")
	tester := ui.NewTester(d.view, 1100, 760)
	tester.SetLocale("en")
	for _, provider := range settingsHistoryProviders {
		if !tester.HasText(settingsLabelFor("en", "settings.history."+provider)) || d.pluginUI.settings.historyDrafts[provider] == nil {
			t.Fatalf("missing independent history editor for %s", provider)
		}
	}
	if count := len(settingsButtons(tester, "Save")); count != 3 {
		t.Fatalf("history page has %d Save buttons", count)
	}
	draft := d.pluginUI.settings.historyDrafts["artboards"]
	draft.limit = 64
	current, _ := d.runtime.History.Snapshot("class-diagrams")
	if _, err := d.runtime.History.Configure(t.Context(), "class-diagrams", 48, current.Revision); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if draft.limit != 64 || d.pluginUI.settings.historyDrafts["class-diagrams"].limit != 48 ||
		d.pluginUI.settings.historyDrafts["mind-maps"].limit != documents.DefaultHistoryLimit {
		t.Fatal("an external update replaced a different provider's draft")
	}
	if jobs := d.settingsResetJobs("history", "mind-maps.visible_count"); len(jobs) != 0 {
		t.Fatal("an unchanged provider inherited a sibling's reset")
	}
	if jobs := d.settingsResetJobs("history", "artboards.visible_count"); len(jobs) != 1 {
		t.Fatal("a provider-specific reset cannot find its changed draft")
	}
	state := &d.pluginUI.settings
	state.contentQuery = "历史数量"
	tester.Frame()
	if count := len(settingsButtons(tester, "Locate")); count != 3 {
		t.Fatalf("history search has %d results, want three", count)
	}
	d.remote.active = "server"
	tester.Frame()
	if count := len(settingsButtons(tester, "Locate")); count != 0 {
		t.Fatal("remote search exposes local provider parameters")
	}
	if len(d.settingsResetScope("documents")) != 0 {
		t.Fatal("remote scope restores local plugin settings")
	}
}

func TestSettingsLocateRevealsLateFieldWithoutMovingItsOrder(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	collapseSettingsExcept(d, "connections")
	d.selectSettingsPage("terminal")
	tester := ui.NewTester(d.view, 980, 620)
	tester.SetLocale("en")
	d.locateSetting("terminal", "terminal.scrollback")
	tester.Frame()
	field, ok := tester.AccessByRole(ui.RoleMenuButton, "Scrollback limit")
	if !ok || field.Offscreen || field.Bounds.Y < 49 || d.pluginUI.settings.scroll.Y <= 0 {
		t.Fatalf("late field was not revealed: %+v", field)
	}
	position, _ := tester.Find("Default position")
	if position.Y >= field.Bounds.Y {
		t.Fatal("locating a field reordered its page")
	}
	before := d.pluginUI.settings.scroll.Y
	tester.Scroll(800, 300, 0, -400)
	tester.Frame()
	if d.pluginUI.settings.scroll.Y >= before {
		t.Fatal("located field prevents the user from scrolling away")
	}
}

func TestConnectionSettingsUseCancelableEditor(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	collapseSettingsExcept(d, "connections")
	d.selectSettingsPage("remote_client")
	tester := ui.NewTester(d.view, 980, 720)
	tester.SetLocale("en")
	if _, present := tester.AccessByRole(ui.RoleTextField, "MCP address"); present {
		t.Fatal("connection form is embedded in the list")
	}
	if err := tester.Click("Add connection…"); err != nil {
		t.Fatal(err)
	}
	if !d.remote.editOpen {
		t.Fatal("Add connection did not open the editor")
	}
	d.remote.draft.Name, d.remote.draft.Address, d.remote.key = "Draft", "https://server.example/mcp", "not-saved"
	if err := tester.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if d.remote.editOpen || d.remote.key != "" || len(d.remote.store.List()) != 0 {
		t.Fatal("cancel persisted a connection or retained the key")
	}
	if err := tester.Click("Add connection…"); err != nil {
		t.Fatal(err)
	}
	d.remote.draft.Name, d.remote.key = "Dismissed", "not-saved"
	tester.Key(0, ui.KeyEscape)
	if d.remote.editOpen || d.remote.key != "" || d.remote.draft.Name != "" || !d.pluginUI.show {
		t.Fatal("Escape did not cancel only the connection editor and clear its key")
	}

}

func TestSettingsDescriptionSearchAndDialogLocation(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	collapseSettingsExcept(d, "documents")
	d.pluginUI.settings.contentQuery = "跳过"
	tester := ui.NewTester(d.view, 1100, 760)
	tester.SetLocale("en")
	label := surfaceLabel("en", "gasset.thumbnail.common.settings.source_limit")
	if !tester.HasText(label) {
		t.Fatal("search omitted a field whose displayed help matches the query")
	}
	d.pluginUI.settings.contentQuery = "MCP address"
	tester.Frame()
	if err := tester.Click("Locate"); err != nil {
		t.Fatal(err)
	}
	if !d.remote.editOpen || !tester.Focused("MCP address") || d.pluginUI.settings.page != "remote_client" {
		t.Fatal("Locate did not open and focus the connection editor field")
	}
}

func TestAutomationPermissionDraftsStayWithTheirWorkspace(t *testing.T) {
	state := automationState{}
	state.selectPermissionWorkspace("first")
	state.writes, state.manageMounts = true, true
	state.selectPermissionWorkspace("second")
	if state.writes || state.manageMounts || state.administration {
		t.Fatal("permissions leaked to another workspace")
	}
	state.administration = true
	state.selectPermissionWorkspace("first")
	if !state.writes || !state.manageMounts || state.administration {
		t.Fatal("the workspace lost its own permission draft")
	}
}

func TestRemotePackageSettingsRespectAvailabilityAndRestoreBusy(t *testing.T) {
	client := &remote.Client{}
	profile := remote.Profile{ID: "server", Name: "Studio server"}
	d := &Desktop{pluginUI: pluginState{settings: settingsState{busy: true}}, remote: remoteState{
		active: "server", views: map[string]remoteBrowser{"server": {profile: profile}}, connections: map[string]remoteConnection{profile.ID: {client: client}},
		plugins: remotePluginState{connection: client, loaded: true, admin: true, details: automation.ProviderDetails{
			Providers: []automation.ProviderInfo{{Manifest: sdk.Manifest{ID: "git", Name: "Git"}, Bundled: true, Enabled: false, InstallationID: "bundled"}},
		}},
	}}
	tester := ui.NewTester(d.remotePluginList, 980, 620)
	tester.SetLocale("en")
	action, ok := tester.AccessByRole(ui.RoleButton, surfaceLabel("en", "gasset.app.plugins.enable"))
	if !ok || !action.Disabled {
		t.Fatalf("remote enable can overlap a settings change: %+v", action)
	}
	if _, found := tester.AccessByRole(ui.RoleButton, settingsLabelFor("en", "settings.uninstall_plugin")); found {
		t.Fatal("built-in package offered uninstall")
	}
	for _, entry := range d.searchEntries(settingsPage{id: "plugin_overview"}) {
		if entry.field == "install_plugin" {
			t.Fatal("remote search advertises unavailable installation")
		}
	}
	d.remotePluginCommand("", nil)
	if d.remote.plugins.busy {
		t.Fatal("remote command started while Settings was writing")
	}
}
