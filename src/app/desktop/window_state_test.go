package desktop

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo"
)

func TestWindowStateStoresSidebarWidthAlongsideNativeGeometry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-state.json")
	if err := os.WriteFile(path, []byte(`{"main":{"x":42,"y":80,"width":900,"height":600,"pixelWidth":1800,"pixelHeight":1200}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &windowStateStore{path: path}
	if _, present := store.sidebarWidth("main"); present {
		t.Fatal("native geometry without a layout should allow migration")
	}
	geometry, err := store.LoadWindowStates()
	if err != nil || geometry["main"].Width != 900 || geometry["main"].PixelWidth != 1800 {
		t.Fatalf("could not read native geometry: %+v (%v)", geometry, err)
	}
	if err := store.saveSidebarWidth("main", 0); err != nil {
		t.Fatal(err)
	}
	if width, present := store.sidebarWidth("main"); !present || width != 0 {
		t.Fatal("an explicit automatic width must take precedence over legacy choices")
	}
	if err := store.saveSidebarWidth("second", 241); err != nil {
		t.Fatal(err)
	}
	resized := mygo.WindowState{X: 22, Y: 55, Width: 1080, Height: 720, PixelWidth: 2160, PixelHeight: 1440}
	var writes sync.WaitGroup
	writes.Go(func() {
		if err := store.SaveWindowStates(map[string]mygo.WindowState{"main": resized}); err != nil {
			t.Error(err)
		}
	})
	writes.Go(func() {
		if err := store.saveSidebarWidth("main", 286); err != nil {
			t.Error(err)
		}
	})
	writes.Wait()
	restored := &windowStateStore{path: path}
	geometry, err = restored.LoadWindowStates()
	if err != nil || len(geometry) != 1 || geometry["main"] != resized {
		t.Fatalf("saving sidebar width lost window geometry: %+v (%v)", geometry, err)
	}
	if got, set := restored.sidebarWidth("main"); !set || got != 286 {
		t.Fatalf("saving geometry lost the main width: %g", got)
	}
	if got, set := restored.sidebarWidth("second"); !set || got != 241 {
		t.Fatalf("saving the main window lost another window's width: %g", got)
	}
	if err := restored.SaveWindowStates(nil); err != nil {
		t.Fatal(err)
	}
	if _, present := restored.sidebarWidth("main"); present {
		t.Fatal("clearing window states retained the sidebar preference")
	}
}
