package thumbnails

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestMaintenanceKeepsOtherWorkspacesAndActiveArtifacts(t *testing.T) {
	service := New(t.Context(), t.TempDir(), nil, nil, nil)
	t.Cleanup(service.Close)
	session := &library.Session{Workspace: library.Workspace{ID: "sample"}, Context: t.Context()}
	other := &library.Session{Workspace: library.Workspace{ID: "other"}, Context: t.Context()}
	key := strings.Repeat("a", 64) + ".png"
	spare := strings.Repeat("b", 64) + ".png"
	data := []byte("derived data")
	ctx := t.Context()
	if err := service.storeCache(ctx, session.Workspace.ID, key, 0, data); err != nil {
		t.Fatal(err)
	}
	if err := service.storeCache(ctx, session.Workspace.ID, spare, 0, data); err != nil {
		t.Fatal(err)
	}
	if err := service.storeCache(ctx, other.Workspace.ID, spare, 0, data); err != nil {
		t.Fatal(err)
	}
	folder, err := workspaceCachePath(session.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(service.stateDir, folder, "catalog.sqlite")
	if err := os.WriteFile(sentinel, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	generation, release := service.cacheLease(session.Workspace.ID, key)
	defer release()
	stats, err := service.Stats(ctx, session)
	if err != nil || stats.Objects != 2 || stats.StoredBytes != int64(len(data)*2) || stats.Leased != 1 {
		t.Fatalf("whole cache: stats=%+v error=%v", stats, err)
	}
	cleaned, err := service.Clean(ctx, session, false)
	if err != nil || cleaned.RemovedObjects != 1 || cleaned.SkippedLeases != 1 {
		t.Fatalf("clean cache: result=%+v error=%v", cleaned, err)
	}
	rebuilt, err := service.Rebuild(ctx, session, []string{CacheType})
	if err != nil || len(rebuilt.Types) != 1 || rebuilt.Types[0].Mode != "on_demand" {
		t.Fatalf("rebuild cache: result=%+v error=%v", rebuilt, err)
	}
	if err := service.storeCache(ctx, session.Workspace.ID, key, generation, data); err == nil {
		t.Fatal("prior generation published after rebuild")
	}
	stats, err = service.Stats(ctx, session)
	if err != nil || stats.Objects != 0 {
		t.Fatalf("new cache: stats=%+v error=%v", stats, err)
	}
	_, releaseNext := service.cacheLease(session.Workspace.ID, key)
	defer releaseNext()
	if err := service.storeCache(ctx, session.Workspace.ID, key, generation+1, data); err != nil {
		t.Fatalf("new generation could not publish: %v", err)
	}
	otherStats, err := service.Stats(ctx, other)
	if err != nil || otherStats.Objects != 1 {
		t.Fatalf("other workspace: stats=%+v error=%v", otherStats, err)
	}
	if body, err := os.ReadFile(sentinel); err != nil || string(body) != "sentinel" {
		t.Fatalf("unrelated file was changed: body=%q error=%v", body, err)
	}
}

func TestCacheRejectsSymlinkedWorkspaceDirectory(t *testing.T) {
	service := New(t.Context(), t.TempDir(), nil, nil, nil)
	t.Cleanup(service.Close)
	other := t.TempDir()
	path, err := workspaceCachePath("fixture")
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(service.stateDir, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 64) + ".png"
	outside := filepath.Join(other, key)
	if err := os.WriteFile(outside, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	session := &library.Session{Workspace: library.Workspace{ID: "fixture"}, Context: t.Context()}
	if _, err := service.Clean(t.Context(), session, false); err == nil {
		t.Fatal("cache clean followed workspace symlink")
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "preserve" {
		t.Fatalf("symlink target changed: body=%q error=%v", body, err)
	}
}

func TestPolicyWritesAreBoundedPersistentAndEnforced(t *testing.T) {
	service := New(t.Context(), t.TempDir(), nil, nil, nil)
	t.Cleanup(service.Close)
	session := &library.Session{Workspace: library.Workspace{ID: "fixture"}, Context: t.Context()}
	ctx := t.Context()
	if service.Policy() != DefaultPolicy() || service.PolicyError() != nil {
		t.Fatal("cache defaults unavailable")
	}
	policy := DefaultPolicy()
	policy.QuotaBytes, policy.AutoCleanup, policy.IntervalSeconds = MinQuotaBytes, true, MinCleanupSeconds
	if err := service.Configure(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if changed, err := loadPolicy(filepath.Join(service.stateDir, "cache-settings.json")); err != nil || changed != policy {
		t.Fatalf("saved cache policy: %+v, %v", changed, err)
	}
	key, newKey := strings.Repeat("a", 64)+".png", strings.Repeat("b", 64)+".png"
	data := make([]byte, MinQuotaBytes/2+1)
	if err := service.storeCache(ctx, session.Workspace.ID, key, 0, data); err != nil {
		t.Fatal(err)
	}
	if err := service.storeCache(ctx, session.Workspace.ID, newKey, 0, data); err != nil {
		t.Fatal(err)
	}
	stats, err := service.Stats(ctx, session)
	if err != nil || stats.Objects != 1 || stats.StoredBytes != int64(len(data)) {
		t.Fatalf("quota not enforced: stats=%+v error=%v", stats, err)
	}
	path, err := workspaceCachePath(session.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(service.stateDir, path, key)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("older thumbnail was retained: %v", err)
	}
	policy.IntervalSeconds--
	if err := service.Configure(ctx, policy); err == nil {
		t.Fatal("accepted unsupported maintenance interval")
	}
	if service.Policy().IntervalSeconds != MinCleanupSeconds {
		t.Fatal("rejected policy changed the current configuration")
	}
}
