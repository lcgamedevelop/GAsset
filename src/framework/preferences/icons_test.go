package preferences

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestCustomIconsPersistArtworkAndResetOnlyManagedCopy(t *testing.T) {
	state, source := t.TempDir(), t.TempDir()
	svg := filepath.Join(source, "Fixture.svg")
	if err := os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="#099" d="M2 2h12v12H2z"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(source, "Unsupported.svg")
	if err := os.WriteFile(bad, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><image href="https://example.test/icon.png"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	raster := filepath.Join(source, "pixel.png")
	file, err := os.Create(raster)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	store := OpenIcons(state)
	imported, err := store.Set(t.Context(), "folder", svg)
	if err != nil || imported.Revision != "1" || len(imported.Overrides) != 1 {
		t.Fatalf("import: %+v, %v", imported, err)
	}
	if _, err := store.Set(t.Context(), "folder", bad); err == nil {
		t.Fatal("unsupported SVG replaced a saved icon")
	}
	if _, err := store.Set(t.Context(), "search", raster); err != nil {
		t.Fatal(err)
	}
	restarted := OpenIcons(state)
	folder, found := restarted.Lookup("folder")
	if !found || folder.SourceName != "Fixture.svg" || folder.Artwork.SVG == nil {
		t.Fatalf("reloaded vector artwork: %+v", folder)
	}
	search, found := restarted.Lookup("search")
	if !found || search.Artwork.Bitmap == nil {
		t.Fatalf("reloaded raster artwork: %+v", search)
	}
	reset, err := restarted.Set(t.Context(), "folder", "")
	if err != nil || reset.Revision != "3" || len(reset.Overrides) != 1 || reset.Overrides[0].ID != "search" {
		t.Fatalf("reset one role: %+v, %v", reset, err)
	}
	if _, err := os.Stat(svg); err != nil {
		t.Fatalf("original vector image was changed: %v", err)
	}
	clean, err := restarted.Set(t.Context(), "", "")
	if err != nil || clean.Revision != "4" || len(clean.Overrides) != 0 {
		t.Fatalf("reset all: %+v, %v", clean, err)
	}
	files, err := os.ReadDir(filepath.Join(state, "custom-icons"))
	if err != nil || len(files) != 1 || files[0].Name() != "index.json" {
		t.Fatalf("managed image cleanup: %v, %v", files, err)
	}
}

func TestMalformedIconIndexIsPreserved(t *testing.T) {
	state := t.TempDir()
	directory := filepath.Join(state, "custom-icons")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(directory, "index.json")
	const invalid = `{"version":1, "overrides": [`
	if err := os.WriteFile(index, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	store := OpenIcons(state)
	if _, err := store.Set(t.Context(), "", ""); err == nil {
		t.Fatal("unsupported profile silently overwritten")
	}
	data, err := os.ReadFile(index)
	if err != nil || string(data) != invalid {
		t.Fatalf("preserve input: %q, %v", data, err)
	}
}
