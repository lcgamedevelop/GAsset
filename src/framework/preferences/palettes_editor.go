package preferences

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type PaletteContrast struct {
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Ratio      float64 `json:"ratio"`
	Minimum    float64 `json:"minimum"`
}

type PalettePreview struct {
	Palette   Palette
	NameValid bool
	Failures  []PaletteContrast
	Valid     bool
}

// PreviewPalette resolves draft colors and reports the same checks used before saving.
func PreviewPalette(profile PaletteProfile) (PalettePreview, error) {
	if err := profile.validateColors(); err != nil {
		return PalettePreview{}, err
	}
	palette := profile.Resolve()
	failures := paletteContrastFailures(palette.Colors)
	nameValid := len(profile.Name) <= 80 && strings.Trim(profile.Name, " \t\n\r\v\f") != "" &&
		strings.IndexFunc(profile.Name, func(r rune) bool { return r <= 0x1f || r == 0x7f }) < 0
	return PalettePreview{Palette: palette, NameValid: nameValid, Failures: failures, Valid: nameValid && len(failures) == 0}, nil
}

// SaveProfile prepares the next palette snapshot. An empty ID creates a profile.
func (settings PaletteSettings) SaveProfile(profile PaletteProfile, id string) (PaletteSettings, string, error) {
	index := slices.IndexFunc(settings.Profiles, func(saved PaletteProfile) bool { return saved.ID == id })
	if id == "" {
		if len(settings.Profiles) >= 64 {
			return settings, "", errors.New("too many custom palettes")
		}
		var uuid [16]byte
		rand.Read(uuid[:])
		uuid[6] = (uuid[6] & 0x0f) | 0x40
		uuid[8] = (uuid[8] & 0x3f) | 0x80
		id = fmt.Sprintf("user.%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
	} else if index < 0 || settings.Profiles[index].Mode != profile.Mode {
		return settings, "", errors.New("custom palette is unavailable for this appearance mode")
	}
	profile.ID = id
	if err := profile.validate(); err != nil {
		return settings, "", err
	}
	if float32(profile.Tone.Hue) == 360 {
		profile.Tone.Hue = 0
	}
	profile.Lightness = maps.Clone(profile.Lightness)
	settings.Profiles = slices.Clone(settings.Profiles)
	if index < 0 {
		settings.Profiles = append(settings.Profiles, profile)
	} else {
		settings.Profiles[index] = profile
	}
	if profile.Mode == "dark" {
		settings.DarkID = id
	} else {
		settings.LightID = id
	}
	return settings, id, nil
}

// RemoveProfile prepares a snapshot without a custom profile, restoring any affected mode.
func (settings PaletteSettings) RemoveProfile(id string) (PaletteSettings, error) {
	index := slices.IndexFunc(settings.Profiles, func(profile PaletteProfile) bool { return profile.ID == id })
	if index < 0 {
		return settings, errors.New("custom palette is unavailable")
	}
	settings.Profiles = slices.Delete(slices.Clone(settings.Profiles), index, index+1)
	if settings.LightID == id {
		settings.LightID = DefaultPalette(false).ID
	}
	if settings.DarkID == id {
		settings.DarkID = DefaultPalette(true).ID
	}
	return settings, nil
}
