package desktop

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type paletteState struct {
	values      preferences.PaletteSettings
	light, dark preferences.Palette
	writeDone   chan struct{}
	err         error
	actionErr   error
	editor      *paletteDraft
	discard     bool
	afterLeave  func()
	remove      bool
	removeID    string
	removeName  string
	removeRev   uint64
}

func (d *Desktop) initializePalettes() {
	value, err := preferences.LoadPaletteSettings(d.stateDir)
	d.applyPaletteSettings(value)
	d.palettes.err = err
}

func (d *Desktop) applyPaletteSettings(value preferences.PaletteSettings) {
	d.palettes.values = value
	d.palettes.light, d.palettes.dark = value.Resolve(false), value.Resolve(true)
}

func (d *Desktop) paletteSettings(c *ui.Context) {
	state := &d.palettes
	if state.err != nil {
		ui.Text(c, state.err.Error()).TextColor(c.Theme().Danger).Wrap()
	}
	if state.actionErr != nil {
		ui.Text(c, state.actionErr.Error()).TextColor(c.Theme().Danger).Wrap()
	}
	ui.Column(c).FillWidth().Padding(12, 4).Gap(4).Children(func() {
		settingsSectionHeading(c.Key("palette-heading"), settingsLabel(c, "settings.section.palettes"))
		ui.Text(c, appLabel(c, "theme.hint")).TextColor(c.Theme().TextMuted).Wrap()
	})
	copyLabel, editLabel, deleteLabel := appLabel(c, "theme.copy"), appLabel(c, "theme.edit"), appLabel(c, "theme.delete")
	layout := newSettingsRecordLayout(c, settingsContentWidth(c), nil, settingsActionColumn{width: settingsResetSize},
		settingsActionColumn{width: settingsChoiceWidth(c)},
		settingsButtonColumn(c, nil, copyLabel), settingsButtonColumn(c, nil, editLabel), settingsButtonColumn(c, nil, deleteLabel))
	for _, mode := range []string{"light", "dark"} {
		selected := d.palette(mode == "dark").ID
		choices := d.paletteChoices(mode)
		name := func(profile preferences.PaletteProfile) string {
			if profile.ID == choices[0].ID {
				return appLabel(c, "theme.builtin."+mode)
			}
			return profile.Name
		}
		index := slices.IndexFunc(choices, func(profile preferences.PaletteProfile) bool { return profile.ID == selected })
		profile := choices[max(0, index)]
		key := "theme-palette-" + mode
		modeLabel, paletteName := appLabel(c, "theme.mode."+mode), name(profile)
		disabled := d.pluginUI.settings.busy || state.writeDone != nil || state.err != nil
		layout.row(c.Key(key+"-row"), 54, "", func() {
			ui.Column(c).FillWidth().MinWidth(0).Padding(4, settingsFormInset).Gap(4).Children(func() {
				ui.Text(c, modeLabel).Wrap()
				ui.Text(c, appLabel(c, "theme.mode_hint."+mode)).FontSize(12 * settingsScale(c)).TextColor(c.Theme().TextMuted).Wrap()
			})
		}, func() {
			d.settingsResetButton(c, modeLabel, "appearance", "palette."+mode)
			settingsChoiceButton(c, key, paletteName, disabled, func(menu *ui.Menu) {
				for _, choice := range choices {
					if menu.Item(name(choice)).ID(choice.ID).Checked(choice.ID == selected).Chosen() {
						d.selectPalette(d.context, mode, choice.ID, state.values.Revision, func(err error) { state.actionErr = err })
					}
				}
			}).Width(layout.actions[1]).MinWidth(0).Shrink(0).Height(layout.actionHeight).Label(modeLabel).Tooltip(paletteName)
			layout.button(c.Key("theme-copy-"+mode), 2, copyLabel, nil, disabled).OnClick(func() {
				d.openPaletteEditor(profile, true, paletteName, appLabel(c, "theme.copy_suffix"))
			})
			if profile.ID != choices[0].ID {
				layout.button(c.Key("theme-edit-"+mode), 3, editLabel, nil, disabled).OnClick(func() {
					d.openPaletteEditor(profile, false, paletteName, "")
				})
				layout.button(c.Key("theme-delete-"+mode), 4, deleteLabel, nil, disabled).OnClick(func() {
					state.remove, state.removeID, state.removeName, state.removeRev = true, profile.ID, profile.Name, state.values.Revision
				})
			} else {
				layout.empty(c.Key("theme-edit-slot"), 3)
				layout.empty(c.Key("theme-delete-slot"), 4)
			}
		})
		settingsRowDivider(c.Key(key + "-rule"))
	}
}

func (d *Desktop) paletteChoices(mode string) []preferences.PaletteProfile {
	choices := []preferences.PaletteProfile{preferences.DefaultPaletteProfile(mode == "dark")}
	for _, profile := range d.palettes.values.Profiles {
		if profile.Mode == mode {
			choices = append(choices, profile)
		}
	}
	return choices
}

func (d *Desktop) selectPalette(ctx context.Context, mode, id string, expected uint64, complete func(error)) {
	value := d.palettes.values
	if value.Revision != expected {
		complete(errors.New("color profiles changed; reload before saving"))
		return
	}
	if mode != "light" && mode != "dark" || !slices.ContainsFunc(d.paletteChoices(mode), func(profile preferences.PaletteProfile) bool { return profile.ID == id }) {
		complete(errors.New("color profile is unavailable for this appearance mode"))
		return
	}
	if mode == "dark" {
		value.DarkID = id
	} else {
		value.LightID = id
	}
	d.savePalettes(ctx, value, complete)
}

func (d *Desktop) savePaletteProfile(ctx context.Context, profile preferences.PaletteProfile, id string, expected uint64, complete func(string, error)) {
	if d.palettes.values.Revision != expected {
		complete("", errors.New("color profiles changed; reload before saving"))
		return
	}
	value, savedID, err := d.palettes.values.SaveProfile(profile, id)
	if err != nil {
		complete("", err)
		return
	}
	d.savePalettes(ctx, value, func(err error) { complete(savedID, err) })
}

func (d *Desktop) removePaletteProfile(ctx context.Context, id string, expected uint64, complete func(error)) {
	if d.palettes.values.Revision != expected {
		complete(errors.New("color profiles changed; reload before saving"))
		return
	}
	value, err := d.palettes.values.RemoveProfile(id)
	if err != nil {
		complete(err)
		return
	}
	d.savePalettes(ctx, value, complete)
}

func (d *Desktop) savePalettes(ctx context.Context, value preferences.PaletteSettings, complete func(error)) {
	state := &d.palettes
	if d.closing || d.pluginUI.settings.busy || state.writeDone != nil || state.err != nil || state.values.Revision == math.MaxUint64 {
		complete(errors.New("color profiles are unavailable for saving"))
		return
	}
	done := make(chan struct{})
	state.writeDone = done
	go func() {
		defer close(done)
		saved, err := persistPaletteSettings(ctx, d.stateDir, value)
		d.window.Update(func() {
			state.writeDone = nil
			if err == nil && !d.closing {
				d.applyPaletteSettings(saved)
				d.refreshActiveArtboardTheme()
			}
			complete(err)
		})
	}()
}

func persistPaletteSettings(ctx context.Context, directory string, value preferences.PaletteSettings) (preferences.PaletteSettings, error) {
	if value.Revision == math.MaxUint64 {
		return value, errors.New("color profiles are unavailable for saving")
	}
	value.Revision++
	return value, preferences.SavePaletteSettings(ctx, directory, value)
}
