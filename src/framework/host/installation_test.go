package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallationBlocksStaleEmbeddedWorkerStarts(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "GAsset.exe")
	if err := os.WriteFile(executable, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := installationFixture(t, executable, dir)
	other := installationFixture(t, executable, dir)
	start := func() error { return nil }
	unexpected := func() error {
		t.Error("a conflicting operation started")
		return nil
	}
	err := old.withEmbeddedStart(func() error {
		if lock, err := other.Install(unexpected); err == nil {
			_ = lock.Close()
			t.Error("replacement acquired the running launch lock")
		}
		return other.withEmbeddedStart(start)
	})
	if err != nil {
		t.Fatalf("simultaneous launches need shared access: %v", err)
	}
	failure := errors.New("test replacement failed")
	if lock, err := old.Install(func() error { return failure }); lock != nil || !errors.Is(err, failure) {
		t.Fatalf("failed replacement retained ownership: %v", err)
	}
	replacement := filepath.Join(dir, "replacement.exe")
	if err := os.WriteFile(replacement, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := old.Install(func() error { return os.Rename(replacement, executable) })
	if err != nil {
		t.Fatal(err)
	}
	if err := other.withEmbeddedStart(unexpected); err == nil {
		t.Error("another profile launched during replacement")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.withEmbeddedStart(unexpected); err == nil {
		t.Fatal("a stale profile launched a worker from the new executable")
	}
	current := installationFixture(t, executable, dir)
	if err := current.withEmbeddedStart(start); err != nil {
		t.Fatalf("the new profile could not launch embedded workers: %v", err)
	}
}

func TestInstallationGuardsThePostExitBundleHandoff(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "GAsset.app")
	executable := filepath.Join(bundle, "Contents", "MacOS", "GAsset")
	if err := os.MkdirAll(filepath.Dir(executable), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := installationFixture(t, executable, dir)
	app.bundle = bundle
	stage := filepath.Join(dir, ".GAsset.app.update-fixture")
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	stagedBundle := filepath.Join(stage, "app", "GAsset.app")
	lock, err := app.Install(func() error { return os.MkdirAll(stagedBundle, 0o700) })
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := app.withEmbeddedStart(func() error { return nil }); err == nil {
		t.Fatal("another profile launched before the prepared bundle swap")
	}
	if next, err := app.Install(func() error { return nil }); err == nil {
		_ = next.Close()
		t.Fatal("another replacement started during the bundle handoff")
	}
	if err := os.Remove(stagedBundle); err != nil {
		t.Fatal(err)
	}
	if err := app.withEmbeddedStart(func() error { return nil }); err != nil {
		t.Fatalf("a completed or rolled back handoff kept workers paused: %v", err)
	}
}

func installationFixture(t *testing.T, path, cache string) *Installation {
	t.Helper()
	installation, err := inspectInstallation(path, cache)
	if err != nil {
		t.Fatal(err)
	}
	return installation
}
