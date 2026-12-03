package plugins

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestIncompleteGitContractKeepsInstalledPackage(t *testing.T) {
	host, err := OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	before, ok := host.Find("git")
	if !ok {
		t.Fatal("prepared Git bundle is missing")
	}
	path := filepath.Join(t.TempDir(), "replacement.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	entry, err := archive.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest := before.Manifest
	manifest.Actions = []string{"status"}
	manifest.Executables = map[string]string{platform(): "worker"}
	manifest.Views = []sdk.UIContribution{{ID: "repositories", Label: "Git", Kind: "repository"}}
	if err := json.NewEncoder(entry).Encode(manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Create("worker"); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := host.PrepareInstall(path); err == nil {
		t.Fatal("accepted an incomplete Git replacement contract")
	}
	after, ok := host.Find("git")
	if !ok || after.Generation != before.Generation || after.InstallationID != before.InstallationID {
		t.Fatalf("invalid archive replaced an active package: %+v", after)
	}
}

func TestBundledGitUpgradeKeepsEnabledStateAndRetiresOldInstallation(t *testing.T) {
	for _, fixture := range []struct {
		name, version string
		actions       []string
		enabled       bool
	}{
		{name: "snapshot comparisons", version: "1.0.0", actions: sdk.GitWorkerActions()},
		{name: "symlink status", version: "1.1.0", enabled: true},
		{name: "direct Git operations", version: "1.2.0", enabled: true},
		{name: "branch history", version: "1.1.1", enabled: true,
			actions: append(sdk.GitWorkerActions(), sdk.GitCaptureComparison, sdk.GitReadComparisonAsset)},
		{name: "SVN with Git enabled", version: "1.3.0", enabled: true,
			actions: append(sdk.GitWorkerActions(), sdk.GitBranchesAction, sdk.GitCaptureComparison, sdk.GitReadComparisonAsset)},
		{name: "SVN with Git disabled", version: "1.3.0",
			actions: append(sdk.GitWorkerActions(), sdk.GitBranchesAction, sdk.GitCaptureComparison, sdk.GitReadComparisonAsset)},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			state := t.TempDir()
			host, err := OpenHost(t.Context(), state, false)
			if err != nil {
				t.Fatal(err)
			}
			packages := host.Packages()
			index := packageIndex(packages, "git")
			if index < 0 || !sdk.SupportsGitComparison(packages[index].Actions) || !sdk.SupportsSVN(packages[index].Actions) {
				t.Skip("build the Git bundle before testing the upgrade")
			}
			bundledVersion := packages[index].Version
			packages[index].Version, packages[index].Enabled = fixture.version, fixture.enabled
			packages[index].BundleDigest = ""
			if fixture.actions != nil {
				packages[index].Actions = fixture.actions
			}
			old := packages[index]
			if err := host.save(packages, host.Revision(), nil); err != nil {
				t.Fatal(err)
			}
			host.CloseScope("")
			upgraded, err := OpenHost(t.Context(), state, false)
			if err != nil {
				t.Fatal(err)
			}
			defer upgraded.CloseScope("")
			packages = upgraded.Packages()
			current := packages[packageIndex(packages, "git")]
			if !fixture.enabled {
				if current.Enabled || current.Generation != old.Generation || current.Source != old.Source {
					t.Fatalf("disabled plugin changed before enablement: %+v", current)
				}
				if err := upgraded.SetEnabled("git", true); err != nil {
					t.Fatal(err)
				}
				packages = upgraded.Packages()
				current = packages[packageIndex(packages, "git")]
			}
			if current.Version != bundledVersion || !current.Enabled || !sdk.SupportsSVN(current.Actions) ||
				!sdk.SupportsGitComparison(current.Actions) || !slices.Contains(current.Actions, sdk.GitBranchesAction) || current.Generation == old.Generation || current.Source == old.Source {
				t.Fatalf("invalid bundled worker migration: %+v", current)
			}
			if _, err := os.Stat(old.Source); !os.IsNotExist(err) {
				t.Fatalf("old bundled worker directory remains: %v", err)
			}
		})
	}
}

func TestBuiltInDisablementSurvivesRestart(t *testing.T) {
	directory := t.TempDir()
	host, err := OpenHost(t.Context(), directory, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(host.Packages()) != 9 {
		t.Fatal("bundled provider set is incomplete")
	}
	if err := host.Remove("image-thumbnails"); err == nil {
		t.Fatal("built-in plugin could be uninstalled")
	}
	if err := host.SetEnabled("image-thumbnails", false); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenHost(t.Context(), directory, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Find("image-thumbnails"); ok {
		t.Fatal("disabled built-in activated after restart")
	}
	if _, ok := reopened.Find("mind-maps"); !ok {
		t.Fatal("unrelated bundle was removed")
	}
	if _, ok := reopened.Find("dcc"); !ok {
		t.Fatal("DCC depends on the image bundle")
	}
	if len(reopened.Contributions()) == 0 {
		t.Fatal("unrelated contributions disappeared")
	}
}

func TestExplorerAddedToOldRegistryOnlyOnce(t *testing.T) {
	dir := t.TempDir()
	registry := filepath.Join(dir, "providers", "packages.json")
	if err := os.Mkdir(filepath.Dir(registry), 0o700); err != nil {
		t.Fatal(err)
	}
	source, err := developmentBundles()
	if err != nil {
		t.Fatal(err)
	}
	var legacy []Package
	for _, entry := range source.Roster.Packages {
		if entry.ID != ExplorerID {
			bundle := openBundle(source, entry)
			if bundle.err != nil {
				t.Fatal(bundle.err)
			}
			legacy = append(legacy, Package{Manifest: bundle.manifest, Builtin: true, Enabled: true})
		}
	}
	if len(legacy) == 0 {
		t.Fatal("prepare the bundled providers before testing migration")
	}
	legacy[0].Enabled = false
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, data, 0o600); err != nil {
		t.Fatal(err)
	}
	host, err := OpenHost(t.Context(), dir, false)
	if err != nil || host.ExplorerGeneration() != "" {
		t.Fatalf("removed built-in activated during registry migration: %v", err)
	}
	if _, found := host.Find(legacy[0].ID); found {
		t.Fatal("registry migration enabled another provider")
	}
	if err := host.SetEnabled(ExplorerID, true); err != nil || host.ExplorerGeneration() == "" {
		t.Fatalf("repaired Explorer package could not be enabled: %v", err)
	}
	if err := host.SetEnabled(ExplorerID, false); err != nil {
		t.Fatal(err)
	}
	host, err = OpenHost(t.Context(), dir, false)
	if err != nil || host.ExplorerGeneration() != "" {
		t.Fatalf("Explorer disablement did not survive restart: %v", err)
	}
}

func TestRegistrySnapshotsAndClosedScopes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	host, err := OpenHost(ctx, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := host.Packages()
	index := packageIndex(snapshot, "class-diagrams")
	snapshot[index].Types[0].Label = "Modified"
	if host.Packages()[index].Types[0].Label == "Modified" {
		t.Fatal("mutable registration escaped")
	}
	_, provider, ok := host.ResourceType("class-diagrams", "class")
	if !ok {
		t.Fatal("registered type is missing")
	}
	if err := host.SetEnabled(provider.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := host.Find(provider.ID); ok {
		t.Fatal("disabled provider remained available")
	}
	host.CloseScope("closed")
	if _, err := host.acquire(ctx, workerKey{scope: "closed", plugin: "mind-maps"}, "inspect"); err == nil {
		t.Fatal("closed scope started another worker")
	}
}
