package preferences

import (
	"regexp"
	"testing"
)

func TestPaletteEditorValidatesAndPreparesChanges(t *testing.T) {
	settings := DefaultPaletteSettings()
	light := DefaultPaletteProfile(false)
	light.Name, light.Tone.Hue = "Studio", 360
	preview, err := PreviewPalette(light)
	if err != nil || !preview.Valid || !preview.NameValid || len(preview.Failures) != 0 || preview.Palette != DefaultPalette(false) {
		t.Fatalf("valid draft = %+v, %v", preview, err)
	}
	added, id, err := settings.SaveProfile(light, "")
	if err != nil || !regexp.MustCompile(`^user\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) ||
		added.LightID != id || added.DarkID != settings.DarkID || len(settings.Profiles) != 0 || added.Profiles[0].Tone.Hue != 0 {
		t.Fatalf("saved draft = %+v, %s, %v", added, id, err)
	}
	light.Lightness["text"] = light.Lightness["window"]
	light.Name = "   "
	preview, err = PreviewPalette(light)
	if err != nil || preview.Valid || preview.NameValid || len(preview.Failures) == 0 ||
		preview.Failures[0] != (PaletteContrast{Foreground: "text", Background: "window", Ratio: 1, Minimum: 4.5}) {
		t.Fatalf("invalid draft = %+v, %v", preview, err)
	}
	if _, _, err := added.SaveProfile(light, id); err == nil {
		t.Fatal("saved an invalid draft")
	}
	if added.Resolve(false).Colors != DefaultPalette(false).Colors {
		t.Fatal("draft changed saved RGB values through a shared map")
	}
	if _, _, err := added.SaveProfile(DefaultPaletteProfile(true), id); err == nil {
		t.Fatal("changed the mode of a saved palette")
	}
	if _, err := added.RemoveProfile(settings.DarkID); err == nil {
		t.Fatal("removed a built-in palette")
	}
	removed, err := added.RemoveProfile(id)
	if err != nil || len(removed.Profiles) != 0 || removed.LightID != settings.LightID || len(added.Profiles) != 1 {
		t.Fatalf("palette fallback = %+v, %v", removed, err)
	}
}
