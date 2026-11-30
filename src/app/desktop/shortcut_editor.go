package desktop

import (
	"errors"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

type shortcutEditor struct {
	open      bool
	id        string
	slot      int
	bindings  []shortcuts.Chord
	focus     bool
	focusRow  bool
	focusSave bool
	recording bool
	invalid   bool
	saveErr   error
}

func (d *Desktop) shortcutSettings(c *ui.Context) {
	state := &d.pluginUI.settings
	width := max(0, settingsContentWidth(c)-2*settingsFormInset)
	controlWidth := min(width, 380*settingsScale(c))
	for _, group := range shortcuts.Groups {
		ui.Text(c.Key(group.ID), appLabel(c, "shortcut.group."+group.ID)).Role(ui.RoleHeading).Level(2).
			Bold().Padding(10, settingsFormInset, 4).Wrap()
		for _, command := range group.Commands {
			title := appLabel(c, "shortcut."+command.ID)
			chords := currentChords(c, command.ID)
			text := shortcutText(chords)
			if text == "" {
				text = appLabel(c, "shortcut.unassigned")
			}
			row := ui.Row(c.Key(command.ID)).MinHeight(38).Padding(4, settingsFormInset)
			if state.focusedField == command.ID {
				row.Background(paletteColors(c).selected)
				d.revealSetting(command.ID, row)
			}
			settingsFormRow(c, row, width, controlWidth, func() {
				ui.Text(c, title).MinWidth(0).Wrap()
			}, func() {
				if !command.Editable() {
					ui.Text(c, text).FillWidth().MinWidth(0).TextAlign(ui.End).Wrap().
						TextColor(c.Theme().TextMuted).Tooltip(appLabel(c, "shortcut.standard_control"))
					return
				}
				d.settingsResetButton(c, title, "shortcuts", command.ID)
				label := fmt.Sprintf(appLabel(c, "shortcut.edit_action"), title)
				button := settingsButton(c.Key("binding"), text).Grow(1).Label(label).
					Disabled(d.settingsResetBusy() || state.err != nil || d.runtime == nil).
					OnClick(func() {
						state.shortcutEdit = shortcutEditor{open: true, id: command.ID, bindings: chords, focus: true, recording: true}
					})
				if state.shortcutEdit.focusRow && state.shortcutEdit.id == command.ID {
					button.Focus()
					state.shortcutEdit.focusRow = false
				}
			})
			settingsRowDivider(c.Key(command.ID + "-rule"))
		}
	}
}

func (editor *shortcutEditor) patch() shortcuts.Patch {
	return shortcuts.Patch{Bindings: map[string][]string{editor.id: shortcuts.Encode(editor.bindings)}}
}

func (editor *shortcutEditor) close() {
	editor.open, editor.focusRow = false, true
}

func (editor *shortcutEditor) capture(event ui.InputEvent) bool {
	if event.Kind != ui.InputKeyDown || !editor.recording {
		return false
	}
	if event.Mods == 0 && event.Key == ui.KeyEscape || event.Mods&^ui.Shift == 0 && event.Key == ui.KeyTab {
		return false
	}
	if event.Repeat || event.Key == ui.KeyUnknown {
		return true
	}
	chord, ok := shortcuts.FromInput(event.Mods, event.Key)
	editor.invalid = !ok
	if ok {
		editor.bindings[editor.slot] = chord
		editor.recording = false
		editor.focusSave = true
	}
	editor.saveErr = nil
	return true
}

func shortcutProblem(c *ui.Context, err error) string {
	var problem *shortcuts.BindingError
	if !errors.As(err, &problem) {
		return err.Error()
	}
	if problem.Other == problem.Action {
		return fmt.Sprintf(appLabel(c, "shortcut.duplicate"), problem.Chord.Label())
	}
	if problem.Other != "" {
		return fmt.Sprintf(appLabel(c, "shortcut.conflict"), problem.Chord.Label(), appLabel(c, "shortcut."+problem.Other))
	}
	if problem.Chord.Key != 0 {
		return fmt.Sprintf(appLabel(c, "shortcut.reserved"), problem.Chord.Label())
	}
	return err.Error()
}

func (d *Desktop) shortcutEditorDialog(c *ui.Context) {
	state := &d.pluginUI.settings
	editor := &state.shortcutEdit
	if !editor.open {
		return
	}
	command, _ := shortcuts.Lookup(editor.id)
	title := appLabel(c, "shortcut."+editor.id)
	saved := currentChords(c, editor.id)
	changed := !slices.Equal(editor.bindings, saved)
	problem := editor.saveErr
	if problem == nil && changed {
		_, problem = state.values.Shortcuts.Apply(editor.patch())
	}
	open := editor.open
	busy := state.busy
	dialog := ui.DialogBase(c.Key("shortcut-editor"), &open, func(backdrop, panel ui.Element) {
		width, height := c.Size()
		colors := paletteColors(c)
		heading := appLabel(c, "shortcut.edit")
		backdrop.Background(ui.RGBA(0, 0, 0, 0.44))
		panel.Width(450).MaxWidth(max(1, width-32)).MaxHeight(max(1, height-32)).Padding(22).Gap(12).
			Radius(7).Background(colors.raised).Border(1, colors.divider).Label(heading).
			Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.28))
		ui.Text(c, heading).Role(ui.RoleHeading).Level(2).FontSize(16).Bold().Wrap()
		ui.Text(c, title).FillWidth().MinWidth(0).Wrap()
		if len(editor.bindings) > 1 {
			defaults := command.Defaults()
			options := make([]string, len(defaults))
			for index, chord := range defaults {
				if command.Directional() {
					options[index] = appLabel(c, "shortcut.direction."+chord.Code())
				} else {
					options[index] = fmt.Sprintf(appLabel(c, "shortcut.binding_number"), index+1)
				}
			}
			settingsChoiceButton(c, "slot", options[editor.slot], busy, func(menu *ui.Menu) {
				for index, option := range options {
					if menu.Item(option).Checked(index == editor.slot).Chosen() {
						editor.slot, editor.focus, editor.recording, editor.invalid, editor.saveErr = index, true, true, false, nil
					}
				}
			}).FillWidth().Label(appLabel(c, "shortcut.choose_binding"))
		}
		recording := appLabel(c, "shortcut.capture_key")
		value := editor.bindings[editor.slot].Label()
		if editor.recording {
			value = recording
		} else if value == "" {
			value = appLabel(c, "shortcut.unassigned")
		}
		record := settingsButton(c.Key("recorder"), value).FillWidth().MinHeight(42).Label(recording).
			Disabled(busy).HandleInput(editor.capture).
			OnClick(func() { editor.recording, editor.invalid, editor.saveErr = true, false, nil })
		if editor.recording || record.Focused() {
			record.Border(1, c.Theme().Focus)
		}
		if editor.focus {
			record.Focus()
			editor.focus = false
		}
		switch {
		case editor.invalid:
			ui.Text(c, appLabel(c, "shortcut.unsupported")).Wrap().TextColor(c.Theme().Danger)
		case problem != nil:
			ui.Text(c, shortcutProblem(c, problem)).Wrap().TextColor(c.Theme().Danger)
		}
		ui.Divider(c)
		ui.Row(c.Key("actions")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			settingsButton(c.Key("clear"), appLabel(c, "shortcut.clear")).Disabled(busy || editor.bindings[editor.slot].Key == 0).
				OnClick(func() {
					editor.bindings[editor.slot] = shortcuts.Chord{}
					editor.recording, editor.invalid, editor.saveErr = false, false, nil
				})
			ui.Spacer(c)
			settingsButton(c.Key("cancel"), appLabel(c, "cancel")).Disabled(busy).OnClick(editor.close)
			canSave := !busy && changed && problem == nil && !editor.invalid
			save := settingsPrimaryButton(c.Key("save"), appLabel(c, "save")).Disabled(!canSave).OnClick(d.saveShortcutEditor)
			if editor.focusSave {
				editor.focusSave = false
				if canSave {
					save.Focus()
				}
			}
		})
	})
	if dialog.Dismissed() && !busy {
		editor.close()
	}
}

func (d *Desktop) saveShortcutEditor() {
	state := &d.pluginUI.settings
	editor := &state.shortcutEdit
	if !editor.open || state.busy || d.closing {
		return
	}
	patch := preferences.DesktopPatch{Shortcuts: new(editor.patch())}
	done := make(chan struct{})
	state.busy, state.writeDone = true, done
	go func() {
		defer close(done)
		_, err := d.runtime.DesktopSettings.Configure(d.context, patch)
		d.window.Update(func() {
			state.busy, state.writeDone = false, nil
			if d.closing {
				return
			}
			editor.saveErr = err
			if err == nil {
				editor.close()
				d.reloadSettings()
				d.savePendingFileSizes()
			}
		})
	}()
}
