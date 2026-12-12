package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func TestPluginStartupNoticeListsBothOriginsAndOpensManagement(t *testing.T) {
	open, managed := true, false
	report := plugins.StartupReport{Failures: []plugins.StartupFailure{
		{ID: "production-media", Name: "Production Media", BuiltIn: true, Reason: plugins.WorkerStartFailed, Disabled: true, Generation: "builtin"},
		{ID: "example", Name: "External Example", Reason: plugins.PackageUnavailable, Generation: "external"},
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		pluginStartupNotice(c, &open, report, func() { managed = true })
	}, 950, 620)
	tester.SetLocale("en")
	for _, text := range []string{"Plugin startup failures", "Production Media", "External Example", "Paused this launch", "Disabled"} {
		if !tester.HasText(text) {
			t.Fatalf("startup dialog lacks %q", text)
		}
	}
	recordPluginStartupImage(t, "plugin-startup-failures.png", tester)
	if err := tester.Click("Manage Plugins"); err != nil {
		t.Fatal(err)
	}
	if open || !managed {
		t.Fatal("management did not dismiss the startup report")
	}
}

func TestPluginRefreshNoticeShowsPreviousInstallationKept(t *testing.T) {
	open := true
	report := plugins.StartupReport{Refreshes: []plugins.RefreshNotice{
		{ID: "unity", Name: "Unity", Reason: plugins.TargetMismatch, Disposition: plugins.PreviousKept},
	}}
	tester := ui.NewTesterWith(func(c *ui.Context) { pluginStartupNotice(c, &open, report, nil) }, 950, 620, ui.TesterOptions{Dark: true})
	tester.SetLocale("en")
	for _, text := range []string{
		"Plugin startup notice", "Unity", "Built-in plugin", "Reason", "Target does not match",
		"Previous installation kept", "Manage Plugins", "Continue",
	} {
		if !tester.HasText(text) {
			t.Fatalf("refresh notice lacks %q", text)
		}
	}
	if tester.HasText("Disabled") || tester.HasText("Paused this launch") {
		t.Fatal("a rejected refresh was presented as an installed worker failure")
	}
	recordPluginStartupImage(t, "plugin-refresh-previous-kept.png", tester)
	if err := tester.Click("Continue"); err != nil {
		t.Fatal(err)
	}
	if open {
		t.Fatal("Continue did not close the refresh notice")
	}
}

func recordPluginStartupImage(t *testing.T, name string, tester *ui.Tester) {
	t.Helper()
	if directory := os.Getenv("GASSET_TEST_ARTIFACTS"); directory != "" {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		encodeErr, closeErr := png.Encode(file, tester.Image()), file.Close()
		if encodeErr != nil || closeErr != nil {
			t.Fatalf("save startup dialog: %v, %v", encodeErr, closeErr)
		}
	}
}

func TestWorkspaceOverviewOpensPluginManagement(t *testing.T) {
	d := &Desktop{
		settings:  library.Settings{Active: "art", Workspaces: []library.Workspace{{ID: "art", Name: "Art Library"}}},
		shellPage: workspaceOverviewPage,
	}
	tester := ui.NewTester(func(c *ui.Context) { d.workspaceContent(c, 1000, 620) }, 1000, 620)
	tester.SetLocale("en")
	for _, text := range []string{"Mounted folders", "No folders mounted.", "Art Library"} {
		if !tester.HasText(text) {
			t.Fatalf("core workspace overview lacks %q", text)
		}
	}
	if err := tester.Click("Manage Plugins"); err != nil {
		t.Fatal(err)
	}
	if !d.pluginUI.show || d.pluginUI.settings.page != "plugin_overview" || d.settings.Active != "art" {
		t.Fatal("managing plugins lost the current workspace")
	}
}
