package plugins

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestSeparateOfficialArchiveBecomesAvailableAndKeepsHealthyPredecessor(t *testing.T) {
	development, err := developmentBundles()
	if err != nil {
		t.Fatal(err)
	}
	var entry bundles.Entry
	for _, candidate := range development.Roster.Packages {
		if candidate.ID == ExplorerID {
			entry = candidate
		}
	}
	if entry.ID == "" {
		t.Fatal("prepare the development layout before testing official archives")
	}
	target := assets.Target()
	data, err := json.Marshal(bundles.Roster{LayoutVersion: 1, Target: target, Channel: "stable", Packages: []bundles.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{bundles.RosterPath: {Data: data}}
	source, err := bundles.Open(files, target, "stable")
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	open := func() *Host {
		t.Helper()
		host, err := OpenHost(t.Context(), state, false, source)
		if err != nil {
			t.Fatal(err)
		}
		return host
	}
	host := open()
	if len(host.Packages()) != 0 || host.StartupReport().HasNotice() || !host.reserved(entry.ID) {
		t.Fatal("missing optional archive changed installation or reservation")
	}
	archive, err := development.Archive(entry)
	if err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(archive)
	_ = archive.Close()
	if err != nil {
		t.Fatal(err)
	}
	name := "plugins/" + entry.ID + "-" + target + ".zip"
	files[name] = &fstest.MapFile{Data: data}
	installed, ok := open().Find(entry.ID)
	if !ok || installed.InstallationID == "" || !installed.Enabled {
		t.Fatal("first valid ZIP did not activate")
	}
	files[name] = &fstest.MapFile{Data: []byte("invalid ZIP")}
	host = open()
	current, ok := host.Find(entry.ID)
	report := host.StartupReport()
	if !ok || current.Generation != installed.Generation || current.InstallationID != installed.InstallationID ||
		len(report.Refreshes) != 1 || report.Refreshes[0].Disposition != PreviousKept || len(report.Failures) != 0 {
		t.Fatalf("rejected refresh changed the active installation: %+v", report)
	}
	_, interrupted, err := host.readAttempt()
	if err != nil || interrupted {
		t.Fatalf("rejected refresh changed the startup journal: %v", err)
	}
}

func TestStartupDisablesEachFailedPackageByOrigin(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	host, err := OpenHost(ctx, state, false)
	if err != nil {
		t.Fatal(err)
	}
	builtin, ok := host.Find("production-media")
	if !ok {
		t.Fatal("build Production Media before testing startup recovery")
	}
	if err := os.Remove(filepath.Join(builtin.Source, filepath.FromSlash(builtin.Executables[platform()]))); err != nil {
		t.Fatal(err)
	}
	external := Package{Manifest: sdk.Manifest{ID: "external-test", Name: "External Test", Protocol: sdk.ProtocolVersion,
		Executables: map[string]string{platform(): "missing"}}, InstallationID: "test", Generation: "external-generation", Enabled: true}
	external.Source = filepath.Join(host.directory, external.ID, external.InstallationID)
	if err := os.MkdirAll(external.Source, 0o700); err != nil {
		t.Fatal(err)
	}
	packages := append(host.Packages(), external)
	if err := host.save(packages, host.Revision(), nil); err != nil {
		t.Fatal(err)
	}

	host, err = OpenHost(ctx, state, false)
	if err != nil {
		t.Fatal(err)
	}
	report := host.StartupReport()
	if report.SafeMode || len(report.Failures) != 2 {
		t.Fatalf("startup report = %+v", report)
	}
	failed := make(map[string]StartupFailure)
	for _, failure := range report.Failures {
		failed[failure.ID] = failure
	}
	if !failed[builtin.ID].BuiltIn || !failed[builtin.ID].Disabled || failed[external.ID].BuiltIn || !failed[external.ID].Disabled {
		t.Fatalf("startup failure did not disable both origins: %+v", failed)
	}
	if _, ok := host.Find(ExplorerID); !ok {
		t.Fatal("healthy built-in contribution was withdrawn")
	}
	for _, original := range []Package{builtin, external} {
		current := host.Packages()[packageIndex(host.Packages(), original.ID)]
		if current.Enabled || current.Active() || current.InstallationID != original.InstallationID {
			t.Fatalf("failed package changed its installation or stayed active: %+v", current)
		}
		if _, err := os.Stat(original.Source); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := OpenHost(ctx, state, false)
	if err != nil || reopened.StartupReport().HasNotice() {
		t.Fatalf("committed disablement did not survive restart: %v", err)
	}
}

func TestInterruptedStartupPreservesUnconfirmedChoices(t *testing.T) {
	state := t.TempDir()
	ctx := t.Context()
	host, err := OpenHost(ctx, state, false)
	if err != nil {
		t.Fatal(err)
	}
	failed, ok := host.Find("mind-maps")
	if !ok {
		t.Fatal("build the bundled providers before testing recovery")
	}
	record := startupAttempt{Pending: true, Failures: []StartupFailure{
		{ID: failed.ID, Name: failed.Name, BuiltIn: true, InstallationID: failed.InstallationID, Generation: failed.Generation, Reason: WorkerStartFailed},
	}}
	if err := host.writeAttempt(record); err != nil {
		t.Fatal(err)
	}

	host, err = OpenHost(ctx, state, false)
	if err != nil {
		t.Fatal(err)
	}
	report := host.StartupReport()
	if !report.SafeMode || !report.Interrupted || len(report.Failures) != 1 || !report.Failures[0].Disabled {
		t.Fatalf("interrupted startup report = %+v", report)
	}
	if len(host.Contributions()) != 0 {
		t.Fatal("safe mode activated a plugin")
	}
	if err := host.SetEnabled(failed.ID, true); err == nil {
		t.Fatal("safe mode started a disabled worker")
	}
	host, err = OpenHost(ctx, state, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, active := host.Find(failed.ID); active {
		t.Fatal("confirmed failure was activated again")
	}
	if _, active := host.Find(ExplorerID); !active {
		t.Fatal("an unconfirmed package lost its saved enablement")
	}
}

func TestFailedStartupSaveWithholdsUnverifiedInstallations(t *testing.T) {
	explorer := Package{Manifest: sdk.Manifest{ID: ExplorerID, Protocol: sdk.ProtocolVersion},
		Builtin: true, Enabled: true, InstallationID: "original", Generation: "original-generation"}
	external := Package{Manifest: sdk.Manifest{ID: "external-test", Protocol: sdk.ProtocolVersion},
		Enabled: true, InstallationID: "external", Generation: "external-generation"}
	host := Host{startup: StartupReport{Failures: []StartupFailure{
		{ID: external.ID, InstallationID: external.InstallationID, Generation: external.Generation,
			Reason: WorkerStartFailed, Disabled: true},
	}}}
	registry := packageRegistry{Packages: []Package{explorer, external}, Revision: "saved"}
	replacement := explorer
	replacement.InstallationID = "checked"
	disableStartupPackage(&external, WorkerStartFailed)

	packages, _, revision := host.unsavedStartup([]Package{replacement, external}, registry)
	if revision != registry.Revision || host.StartupReport().Failures[0].Disabled {
		t.Fatal("startup reported disablement before saving it")
	}
	for _, pkg := range packages {
		if pkg.Active() || !pkg.Enabled {
			t.Fatalf("effective and saved states were not kept apart for %s: %+v", pkg.ID, pkg)
		}
	}
	if packages[0].InstallationID != explorer.InstallationID {
		t.Fatal("failed save replaced a saved installation")
	}
}
