package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
)

func TestSoftwareUpdatesInGeneralSettings(t *testing.T) {
	d := consolidatedSettingsDesktop(t)
	d.updates.status = automation.DesktopUpdateStatus{CurrentVersion: "0.0.1", Phase: updateUnavailable}
	tester := ui.NewTester(d.view, 1120, 940)
	for _, locale := range []string{"en", "zh-Hans"} {
		tester.SetLocale(locale)
		for _, key := range []string{"section", "unavailable"} {
			if text := settingsLabelFor(locale, "updates."+key); !tester.HasText(text) {
				t.Fatalf("General is missing %q", text)
			}
		}
		if !tester.HasText(settingsLabelFor(locale, "updates.current_version") + " 0.0.1") {
			t.Fatal("General did not identify the installed version")
		}
		check := settingsLabelFor(locale, "updates.check")
		if action, ok := tester.AccessByRole(ui.RoleButton, check); !ok || !action.Disabled {
			t.Fatalf("unsigned installation must disable %q: %+v", check, action)
		}
	}

	tester.SetLocale("en")
	d.updates.candidate = &mygo.Update{Version: "0.0.2", Notes: "Restore the selected folder."}
	d.updates.status = automation.DesktopUpdateStatus{
		Enabled: true, CurrentVersion: "0.0.1", Phase: updateAvailable,
		AvailableVersion: d.updates.candidate.Version, Notes: d.updates.candidate.Notes,
	}
	tester.Frame()
	for _, text := range []string{"Available version 0.0.2", "Restore the selected folder."} {
		if !tester.HasText(text) {
			t.Fatalf("available update is missing %q", text)
		}
	}
	if action, ok := tester.AccessByRole(ui.RoleButton, "Install and restart"); !ok || action.Disabled {
		t.Fatalf("available update must offer an install action: %+v", action)
	}

	d.updates.status.Phase = updateRestart
	tester.Frame()
	if action, ok := tester.AccessByRole(ui.RoleButton, "Restart now"); !ok || action.Disabled {
		t.Fatalf("staged update must offer a restart action: %+v", action)
	}
	d.pluginUI.settings.contentQuery = "软件更新"
	tester.Frame()
	locate, ok := tester.AccessByRole(ui.RoleButton, "Locate")
	if !ok || locate.Offscreen || !tester.HasText("Software updates") {
		t.Fatal("the bilingual search did not find Software updates")
	}
	tester.ClickAt(locate.Bounds.X+locate.Bounds.W/2, locate.Bounds.Y+locate.Bounds.H/2)
	if state := d.pluginUI.settings; state.page != "general" || state.focusedField != "software_updates" {
		t.Fatalf("the update result did not locate its section: page %q, field %q", state.page, state.focusedField)
	}
}

func TestSoftwareUpdateInstallRequiresTheCheckedVersion(t *testing.T) {
	d := &Desktop{}
	if err := d.requestUpdateCheck(); !errors.Is(err, mygo.ErrUpdatesDisabled) {
		t.Fatalf("an unsigned build allowed an update check: %v", err)
	}
	d.updates.status = automation.DesktopUpdateStatus{
		Enabled: true, CurrentVersion: "0.0.1", AvailableVersion: "0.0.2", Phase: updateAvailable,
	}
	d.updates.candidate = &mygo.Update{Version: "0.0.2"}
	if start, err := d.prepareUpdateInstall("0.0.3"); start != nil || err == nil || d.updates.status.Phase != updateAvailable {
		t.Fatalf("a stale candidate changed the update operation: %+v, %v", d.updates.status, err)
	}
	if start, err := d.prepareUpdateInstall("0.0.2"); start == nil || err != nil || d.updates.status.Phase != updateInstalling {
		t.Fatalf("the checked update was not admitted: %+v, %v", d.updates.status, err)
	}
	if start, err := d.prepareUpdateInstall("0.0.2"); start != nil || err == nil {
		t.Fatal("a second install was admitted")
	}
	if err := d.requestUpdateCheck(); err == nil {
		t.Fatal("an update check was admitted while an install was pending")
	}
	d.updates.status.Phase = updateRestart
	d.palettes.discard = true
	if start, err := d.prepareUpdateInstall("0.0.2"); start != nil || err == nil {
		t.Fatal("a restart was admitted while an unsaved palette needs confirmation")
	}
}
