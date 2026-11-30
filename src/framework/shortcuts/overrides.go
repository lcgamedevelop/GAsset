package shortcuts

import (
	"fmt"
	"maps"
	"runtime"
	"slices"

	mygoterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

var terminalControlBindings = mygoterminal.DefaultKeybinds()

// Overrides is an immutable snapshot. A missing action uses its platform defaults.
type Overrides struct {
	bindings map[string][]Chord
}

type Patch struct {
	Bindings map[string][]string `json:"bindings,omitempty" jsonschema:"Binding slots by action ID. Use an empty array to clear the action or an empty string to clear one slot."`
	Reset    []string            `json:"reset,omitempty" jsonschema:"Action IDs to restore to their platform defaults."`
	ResetAll bool                `json:"resetAll,omitempty" jsonschema:"Restore every shortcut before applying supplied bindings."`
}

type BindingError struct {
	Action string
	Other  string
	Chord  Chord
	Reason string
}

func (e *BindingError) Error() string {
	if e.Other != "" {
		return fmt.Sprintf("shortcut %s for %s conflicts with %s", e.Chord.Label(), e.Action, e.Other)
	}
	return fmt.Sprintf("shortcut %s: %s", e.Action, e.Reason)
}

func (value *Overrides) Has(id string) bool {
	if value == nil {
		return false
	}
	_, ok := value.bindings[id]
	return ok
}

func (value *Overrides) Chords(id string) []Chord {
	if value != nil {
		if bindings, ok := value.bindings[id]; ok {
			return slices.Clone(bindings)
		}
	}
	command, _ := Lookup(id)
	return slices.Clone(command.Defaults())
}

func (value *Overrides) Apply(patch Patch) (*Overrides, error) {
	next := &Overrides{bindings: make(map[string][]Chord)}
	if value != nil && !patch.ResetAll {
		maps.Copy(next.bindings, value.bindings)
	}
	for _, id := range patch.Reset {
		if err := checkEditable(id); err != nil {
			return value, err
		}
		delete(next.bindings, id)
	}
	// Walk keys in a stable order so repeated validation reports the same action.
	var unavailable error
	for _, id := range slices.Sorted(maps.Keys(patch.Bindings)) {
		if err := checkEditable(id); err != nil {
			return value, err
		}
		command, _ := Lookup(id)
		input, defaults := patch.Bindings[id], command.Defaults()
		if len(input) > len(defaults) {
			return value, &BindingError{Action: id, Reason: "too many binding slots"}
		}
		bindings := make([]Chord, len(defaults))
		for i, encoded := range input {
			chord, err := parseChord(encoded)
			if err != nil {
				return value, &BindingError{Action: id, Reason: err.Error()}
			}
			if unavailable == nil && chord.Key != 0 && !chord.Matches(defaults[i].Modifiers(), defaults[i].Key) && reserved(command, chord) {
				unavailable = &BindingError{Action: id, Chord: chord, Reason: "reserved key combination"}
			}
			bindings[i] = chord
		}
		if slices.EqualFunc(bindings, defaults, sameBinding) {
			delete(next.bindings, id)
		} else {
			next.bindings[id] = bindings
		}
	}
	if len(next.bindings) == 0 {
		return nil, nil
	}
	if value != nil && maps.EqualFunc(next.bindings, value.bindings, slices.Equal[[]Chord]) {
		return value, nil
	}
	if err := next.validateConflicts(patch); err != nil {
		return value, err
	}
	if unavailable != nil {
		return value, unavailable
	}
	return next, nil
}

func checkEditable(id string) error {
	command, known := Lookup(id)
	if !known {
		return &BindingError{Action: id, Reason: "unknown action"}
	}
	if !command.Editable() {
		return &BindingError{Action: id, Reason: "standard control binding"}
	}
	return nil
}

func sameBinding(a, b Chord) bool {
	return a.Key == b.Key && a.Modifiers() == b.Modifiers()
}

func reserved(command Command, chord Chord) bool {
	mods, key := chord.Modifiers(), chord.Key
	if key == ui.KeyEscape && mods == 0 {
		return command.ID != "clear_search" && command.ID != "return_to_files"
	}
	if key == ui.KeyTab {
		return command.ID != "complete_path" && mods&^ui.Shift == 0
	}
	if command.scope()&terminal != 0 {
		for _, keybind := range terminalControlBindings {
			if chord.Matches(keybind.Mods, keybind.Key) {
				return true
			}
		}
		// Keep the shell's ordinary keystrokes, including control-letter
		// sequences and the terminal's clipboard combinations.
		return !(key >= ui.KeyF1 && key <= ui.KeyF12 ||
			mods&ui.Shift != 0 && mods&(ui.Cmd|ui.Ctrl) != 0 ||
			runtime.GOOS == "darwin" && mods&ui.Super != 0 && !chord.EditsText())
	}
	if command.ID == "complete_path" || command.ID == "clear_search" {
		return chord.EditsText()
	}
	if command.scope()&fileResults != 0 && command.scope()&^fileResults != 0 && NativeResultKey(chord) {
		return true
	}
	return false
}

// NativeResultKey identifies keys that MyGo handles in file list controls.
func NativeResultKey(chord Chord) bool {
	mods := chord.Modifiers()
	switch chord.Key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return mods == 0 || mods == ui.Shift || runtime.GOOS != "darwin" && mods == ui.Ctrl
	case ui.KeyEnter, ui.KeyContextMenu:
		return mods == 0
	case ui.KeyF10:
		return mods == ui.Shift
	case ui.KeyA:
		return mods == ui.Cmd
	case ui.KeySpace:
		return runtime.GOOS != "darwin" && mods == ui.Ctrl
	default:
		return false
	}
}

func (value *Overrides) validateConflicts(patch Patch) error {
	type assigned struct {
		command Command
		chord   Chord
	}
	byChord := make(map[struct {
		mods ui.Modifiers
		key  ui.Key
	}][]assigned)
	for _, group := range Groups {
		for _, command := range group.Commands {
			if !command.Editable() {
				continue
			}
			for _, chord := range value.Chords(command.ID) {
				if chord.Key == 0 {
					continue
				}
				key := struct {
					mods ui.Modifiers
					key  ui.Key
				}{chord.Modifiers(), chord.Key}
				for _, earlier := range byChord[key] {
					if command.scope()&earlier.command.scope() != 0 {
						id, other := command.ID, earlier.command.ID
						if _, ok := patch.Bindings[other]; ok || slices.Contains(patch.Reset, other) {
							id, other = other, id
						}
						return &BindingError{Action: id, Other: other, Chord: chord}
					}
				}
				byChord[key] = append(byChord[key], assigned{command, chord})
			}
		}
	}
	return nil
}

func Encode(chords []Chord) []string {
	result := make([]string, len(chords))
	for i, chord := range chords {
		result[i] = chord.String()
	}
	return result
}

func (value *Overrides) EncodedOverrides() map[string][]string {
	if value == nil {
		return nil
	}
	encoded := make(map[string][]string, len(value.bindings))
	for id, chords := range value.bindings {
		encoded[id] = Encode(chords)
	}
	return encoded
}

type Action struct {
	ID        string   `json:"id"`
	Group     string   `json:"group"`
	Editable  bool     `json:"editable"`
	Effective []string `json:"effective"`
	Defaults  []string `json:"defaults"`
}

type Snapshot struct {
	Platform string   `json:"platform"`
	Actions  []Action `json:"actions"`
}

func (value *Overrides) Snapshot() Snapshot {
	snapshot := Snapshot{Platform: runtime.GOOS}
	for _, group := range Groups {
		for _, command := range group.Commands {
			snapshot.Actions = append(snapshot.Actions, Action{
				ID: command.ID, Group: group.ID, Editable: command.Editable(),
				Effective: Encode(value.Chords(command.ID)), Defaults: Encode(command.Defaults()),
			})
		}
	}
	return snapshot
}
