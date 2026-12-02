package thumbnails

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTruncatedCacheEntryIsRejected(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), t.TempDir(), nil, nil, nil)
	t.Cleanup(service.Close)
	name := strings.Repeat("a", 64) + ".png"
	if err := service.storeCache(t.Context(), "test", name, 0, data.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.readCache(t.Context(), "test", name, 0, 128); err != nil {
		t.Fatalf("valid cache failed: %v", err)
	}
	folder, err := workspaceCachePath("test")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.stateDir, folder, name)
	if err := os.WriteFile(path, data.Bytes()[:len(data.Bytes())-20], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.readCache(t.Context(), "test", name, 0, 128); err == nil {
		t.Fatal("truncated pixel data accepted as a cached thumbnail")
	}
}

func TestPreviewStoresShareContentAndExpireIndependently(t *testing.T) {
	var clock atomic.Int64
	clock.Store(1_800_000_000)
	now := func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	s := newService(t.Context(), t.TempDir(), nil, nil, nil, now)
	t.Cleanup(s.Close)
	ctx := t.Context()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	pixels := pngBytes.Bytes()
	content := keyOf(string(pixels))
	for _, scope := range []string{"first", "second"} {
		if err := s.publishStored(ctx, generatedStore, scope, scope, content, cachedPreview{Revision: scope}, pixels, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.StoreDownloaded(ctx, "connected-account", "revision", pixels); err != nil {
		t.Fatal(err)
	}
	s.cacheMu.Lock()
	store := s.stores[generatedStore]
	rows, err := store.records(ctx, "")
	s.cacheMu.Unlock()
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("one physical object expected: %v, %v", rows.Values, err)
	}
	clock.Add(8 * 86400)
	s.sweepStores(ctx)
	if _, err := s.ReadDownloaded(ctx, "connected-account", "revision"); err == nil {
		t.Fatal("expired download still served")
	}
	for _, scope := range []string{"first", "second"} {
		found, _, err := s.lookupStored(ctx, generatedStore, scope)
		if err != nil || found != content {
			t.Fatalf("generated alias %s released with the downloaded thumbnails: %s, %v", scope, found, err)
		}
	}
	s.cacheMu.Lock()
	store.pins[content]++
	s.cacheMu.Unlock()
	clock.Add(30 * 86400)
	s.sweepStores(ctx)
	s.cacheMu.Lock()
	rows, err = store.records(ctx, "")
	delete(store.pins, content)
	s.cacheMu.Unlock()
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("leased data was reclaimed: %v, %v", rows.Values, err)
	}
	s.sweepStores(ctx)
	s.cacheMu.Lock()
	rows, err = store.records(ctx, "")
	s.cacheMu.Unlock()
	if err != nil || len(rows.Values) != 0 {
		t.Fatalf("released data did not expire: %v, %v", rows.Values, err)
	}
}
