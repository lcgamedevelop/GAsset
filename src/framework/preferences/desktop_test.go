package preferences

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopPreferencesPersistAndRejectUnknownValues(t *testing.T) {
	directory := t.TempDir()
	value, err := LoadDesktop(directory)
	if err != nil || value != DefaultDesktop() {
		t.Fatalf("first launch = %+v, %v", value, err)
	}
	value.Language = "en"
	value.Theme = "dark"
	value.FileLayout = "Tree"
	value.FileOpen = OpenInFileInformation
	value.FileInfoOnHover = false
	value.WindowClose = "minimize"
	value.FontSize = 16
	value.FileTableAlignment = FileTableCenter
	value.InternalDrop = CopyOnInternalDrop
	value.Terminal.Position = TerminalRight
	value.Terminal.FontSize = 18
	value.Terminal.Scrollback = 0
	if err := SaveDesktop(context.Background(), directory, value); err != nil {
		t.Fatal(err)
	}
	invalid := value
	invalid.WindowClose = "hide"
	if err := SaveDesktop(context.Background(), directory, invalid); err == nil {
		t.Fatal("saved an invalid window close action")
	}
	invalid = value
	invalid.FileTableAlignment = "justify"
	if err := SaveDesktop(t.Context(), directory, invalid); err == nil {
		t.Fatal("saved an invalid file table alignment")
	}
	invalid = value
	invalid.Terminal.ScrollSpeed = 0
	if err := SaveDesktop(t.Context(), directory, invalid); err == nil {
		t.Fatal("saved an invalid terminal scroll speed")
	}
	got, err := LoadDesktop(directory)
	if err != nil || got != value {
		t.Fatalf("loaded %+v, %v; want %+v", got, err, value)
	}

	if err := os.WriteFile(filepath.Join(directory, "desktop-settings.json"), []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadDesktop(directory); err == nil || got != DefaultDesktop() {
		t.Fatalf("unsupported version returned %+v, %v", got, err)
	}

	if err := os.WriteFile(filepath.Join(directory, "desktop-settings.json"),
		[]byte(`{"version":1,"values":{"fileLayout":"Grid","inspector":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadDesktop(directory); err != nil || got.FileOpen != OpenInSystemApplication ||
		got.FileLayout != "Grid" || !got.FileInfoOnHover || got.FileTableAlignment != FileTableStart ||
		got.Terminal != DefaultDesktop().Terminal {
		t.Fatalf("older settings returned %+v, %v", got, err)
	}
}
