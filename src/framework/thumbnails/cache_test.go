package thumbnails

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
