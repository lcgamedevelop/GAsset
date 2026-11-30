package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func (d *Desktop) openPaletteEditor(profile preferences.PaletteProfile, duplicate bool, name, suffix string) {
	state := &d.palettes
	state.actionErr = nil
	id := profile.ID
	if duplicate {
		characters := []rune(name)
		name = string(characters[:min(18, len(characters))]) + suffix
		id = ""
	}
	state.editor = newPaletteDraft(profile, id, name, state.values.Revision)
}

func (d *Desktop) finishPaletteEditor() {
	state := &d.palettes
	draft := state.editor
	if draft == nil || state.writeDone != nil {
		return
	}
	profile, valid := draft.profile()
	if !valid {
		return
	}
	d.savePaletteProfile(d.context, profile, draft.id, draft.revision, func(_ string, err error) {
		if state.editor == draft {
			if err == nil {
				state.editor = nil
			} else {
				draft.err = err
			}
		}
	})
}

func (d *Desktop) reloadPaletteEditor() {
	draft := d.palettes.editor
	if draft == nil {
		return
	}
	d.leavePaletteEditor(func() {
		locale := d.pluginUI.settings.values.Language
		for _, mode := range []string{"light", "dark"} {
			for i, profile := range d.paletteChoices(mode) {
				if profile.ID != draft.sourceID {
					continue
				}
				name := profile.Name
				if i == 0 {
					name = surfaceLabel(locale, "gasset.app.theme.builtin."+mode)
				}
				d.openPaletteEditor(profile, draft.id == "", name, surfaceLabel(locale, "gasset.app.theme.copy_suffix"))
				return
			}
		}
	})
}

func (d *Desktop) leavePaletteEditor(after func()) {
	state := &d.palettes
	if state.editor != nil {
		if state.writeDone != nil || state.discard {
			return
		}
		if state.editor.dirty() {
			state.discard, state.afterLeave = true, after
			d.window.Invalidate()
			return
		}
		state.editor = nil
	}
	if after != nil {
		after()
	}
}

func (d *Desktop) paletteDialogs(c *ui.Context) {
	state := &d.palettes
	if state.discard {
		choice := ui.AlertDialog(c.Key("theme-discard-dialog"), &state.discard,
			appLabel(c, "theme.discard_title"), appLabel(c, "theme.discard_hint"),
			appLabel(c, "theme.continue"), appLabel(c, "theme.discard"))
		if !state.discard {
			after := state.afterLeave
			state.afterLeave = nil
			if choice == 1 {
				state.editor = nil
				if after != nil {
					after()
				}
			}
		}
	}
	if state.remove {
		choice := ui.AlertDialog(c.Key("theme-delete-dialog"), &state.remove,
			appLabel(c, "theme.remove_title"), state.removeName+"\n"+appLabel(c, "theme.remove_hint"),
			appLabel(c, "cancel"), appLabel(c, "theme.confirm_remove"))
		if choice == 1 {
			d.removePaletteProfile(d.context, state.removeID, state.removeRev, func(err error) { state.actionErr = err })
		}
	}
}
