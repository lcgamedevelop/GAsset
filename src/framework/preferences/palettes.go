package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const paletteSettingsFile = "palette-settings.json"

const (
	PaletteWindow = iota
	PaletteSidebar
	PaletteSurface
	PaletteRaised
	PaletteText
	PaletteTextMuted
	PaletteTextDisabled
	PaletteDivider
	PaletteControlBorder
	PaletteHover
	PaletteSelected
	PaletteFocus
	PaletteAction
	PaletteActionText
	PaletteTrack
	paletteRoleCount
)

var paletteRoles = [paletteRoleCount]string{
	"window", "sidebar", "surface", "raised", "text", "text_muted", "text_disabled", "divider",
	"control_border", "hover", "selected", "focus", "action", "action_text", "track",
}

func PaletteRole(name string) (int, bool) {
	index := slices.Index(paletteRoles[:], name)
	return index, index >= 0
}

func PaletteRoleNames() []string {
	return slices.Clone(paletteRoles[:])
}

type Palette struct {
	ID     string
	Mode   string
	Colors [paletteRoleCount]uint32
}

type PaletteTone struct {
	Hue        float64 `json:"hue"`
	Saturation float64 `json:"saturation"`
}

type PaletteProfile struct {
	Version   int                `json:"schema_version"`
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Mode      string             `json:"mode"`
	Tone      PaletteTone        `json:"tone"`
	Lightness map[string]float64 `json:"lightness"`
}

type PaletteSettings struct {
	Revision uint64           `json:"revision,string"`
	LightID  string           `json:"light_palette_id"`
	DarkID   string           `json:"dark_palette_id"`
	Profiles []PaletteProfile `json:"custom_palettes"`
}

type paletteFile struct {
	Version int             `json:"version"`
	Values  PaletteSettings `json:"values"`
}

var builtinPaletteProfiles = sync.OnceValue(func() [2]PaletteProfile {
	data, err := assets.Read("builtin-palettes.json")
	if err != nil {
		panic(err)
	}
	var values [2]PaletteProfile
	if err := json.Unmarshal(data, &values); err != nil {
		panic(err)
	}
	return values
})

var builtinPalettes = sync.OnceValue(func() [2]Palette {
	profiles := builtinPaletteProfiles()
	return [2]Palette{profiles[0].Resolve(), profiles[1].Resolve()}
})

func DefaultPaletteSettings() PaletteSettings {
	profiles := builtinPaletteProfiles()
	return PaletteSettings{LightID: profiles[0].ID, DarkID: profiles[1].ID}
}

func DefaultPalette(dark bool) Palette {
	if dark {
		return builtinPalettes()[1]
	}
	return builtinPalettes()[0]
}

func DefaultPaletteProfile(dark bool) PaletteProfile {
	profiles := builtinPaletteProfiles()
	value := profiles[0]
	if dark {
		value = profiles[1]
	}
	value.Lightness = maps.Clone(value.Lightness)
	return value
}

func (settings PaletteSettings) Resolve(dark bool) Palette {
	index, id := 0, settings.LightID
	if dark {
		index, id = 1, settings.DarkID
	}
	builtin := builtinPalettes()[index]
	for _, profile := range settings.Profiles {
		if profile.ID == id && profile.Mode == builtin.Mode {
			return profile.Resolve()
		}
	}
	return builtin
}

func (profile PaletteProfile) Resolve() Palette {
	result := Palette{ID: profile.ID, Mode: profile.Mode}
	// The original renderer computes channels from single-precision stored HSL components.
	hue := float64(float32(profile.Tone.Hue))
	saturation := float64(float32(profile.Tone.Saturation))
	for i, role := range paletteRoles {
		lightness := float64(float32(profile.Lightness[role]))
		chroma := saturation * min(lightness, 1-lightness)
		channel := func(offset float64) uint32 {
			position := math.Mod(offset+hue/30, 12)
			distance := max(-1, min(position-3, 9-position, 1))
			return uint32(math.Round(max(0, min(1, lightness-chroma*distance)) * 255))
		}
		result.Colors[i] = channel(0)<<16 | channel(8)<<8 | channel(4)
	}
	return result
}

func (profile *PaletteProfile) UnmarshalJSON(data []byte) error {
	type fields PaletteProfile
	value := fields{Tone: PaletteTone{Hue: -1, Saturation: -1}}
	wire := struct {
		*fields
		Lightness map[string]*float64 `json:"lightness"`
	}{fields: &value}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	value.Lightness = make(map[string]float64, len(wire.Lightness))
	for role, lightness := range wire.Lightness {
		if lightness == nil {
			return fmt.Errorf("invalid custom palette lightness for %s", role)
		}
		value.Lightness[role] = *lightness
	}
	*profile = PaletteProfile(value)
	return nil
}

func (settings PaletteSettings) validate() error {
	if len(settings.Profiles) > 64 {
		return errors.New("too many custom palettes")
	}
	defaults := DefaultPaletteSettings()
	modes := map[string]string{defaults.LightID: "light", defaults.DarkID: "dark"}
	for _, profile := range settings.Profiles {
		if err := profile.validate(); err != nil {
			return err
		}
		if _, exists := modes[profile.ID]; exists {
			return errors.New("duplicate custom palette identifier")
		}
		modes[profile.ID] = profile.Mode
	}
	if modes[settings.LightID] != "light" || modes[settings.DarkID] != "dark" {
		return errors.New("selected palette is unavailable for its appearance mode")
	}
	return nil
}

func (profile PaletteProfile) validate() error {
	if len(profile.ID) < 6 || len(profile.ID) > 96 || !strings.HasPrefix(profile.ID, "user.") ||
		strings.HasSuffix(profile.ID, ".") || strings.IndexFunc(profile.ID, invalidPaletteIDRune) >= 0 {
		return errors.New("invalid custom palette identifier")
	}
	preview, err := PreviewPalette(profile)
	if err != nil {
		return err
	}
	if !preview.NameValid {
		return errors.New("invalid custom palette name")
	}
	if !preview.Valid {
		return fmt.Errorf("palette %q does not meet contrast requirements", profile.ID)
	}
	return nil
}

func (profile PaletteProfile) validateColors() error {
	if profile.Version != 1 || (profile.Mode != "light" && profile.Mode != "dark") {
		return errors.New("invalid custom palette version or appearance mode")
	}
	// Saved profiles can use the float32 representation of the saturation ceiling.
	if !validPaletteComponent(profile.Tone.Hue, 360) ||
		!validPaletteComponent(profile.Tone.Saturation, float64(float32(0.2))) || len(profile.Lightness) != paletteRoleCount {
		return errors.New("invalid custom palette tone or color roles")
	}
	for _, role := range paletteRoles {
		value, found := profile.Lightness[role]
		if !found || !validPaletteComponent(value, 1) {
			return fmt.Errorf("invalid custom palette lightness for %s", role)
		}
	}
	return nil
}

func invalidPaletteIDRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
}

func validPaletteComponent(value, upper float64) bool {
	return value >= 0 && value <= upper
}

func paletteContrastFailures(colors [paletteRoleCount]uint32) []PaletteContrast {
	failures := []PaletteContrast{}
	var brightness [paletteRoleCount]float64
	linear := func(channel uint32) float64 {
		unit := float64(channel) / 255
		if unit <= 0.04045 {
			return unit / 12.92
		}
		return math.Pow((unit+0.055)/1.055, 2.4)
	}
	for i, rgb := range colors {
		brightness[i] = 0.2126*linear(rgb>>16) + 0.7152*linear(rgb>>8&255) + 0.0722*linear(rgb&255)
	}
	check := func(foreground, background int, minimum float64) {
		a, b := brightness[foreground], brightness[background]
		ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05)
		if ratio < minimum {
			failures = append(failures, PaletteContrast{
				Foreground: paletteRoles[foreground], Background: paletteRoles[background],
				Ratio: ratio, Minimum: minimum,
			})
		}
	}
	for _, background := range []int{PaletteWindow, PaletteSidebar, PaletteSurface, PaletteRaised, PaletteHover, PaletteSelected} {
		check(PaletteText, background, 4.5)
		check(PaletteTextMuted, background, 4.5)
		check(PaletteControlBorder, background, 3)
		check(PaletteFocus, background, 3)
	}
	check(PaletteActionText, PaletteAction, 4.5)
	check(PaletteAction, PaletteTrack, 3)
	check(PaletteText, PaletteTrack, 3)
	return failures
}

func LoadPaletteSettings(stateDir string) (PaletteSettings, error) {
	defaults := DefaultPaletteSettings()
	data, err := (library.Root{Path: stateDir}).ReadBounded(context.Background(), paletteSettingsFile, 256<<10)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	file := paletteFile{Values: defaults}
	if err := json.Unmarshal(data, &file); err != nil {
		return defaults, fmt.Errorf("decode palette settings: %w", err)
	}
	if file.Version != 1 {
		return defaults, errors.New("unsupported palette settings version")
	}
	if err := file.Values.validate(); err != nil {
		return defaults, err
	}
	return file.Values, nil
}

func SavePaletteSettings(ctx context.Context, stateDir string, value PaletteSettings) error {
	if err := value.validate(); err != nil {
		return err
	}
	return library.ReplaceFileContext(ctx, filepath.Join(stateDir, paletteSettingsFile), func(file *os.File) error {
		return json.NewEncoder(file).Encode(paletteFile{Version: 1, Values: value})
	})
}

// ImportLegacyPalettes seeds the palette record independently of prior Go desktop preferences.
