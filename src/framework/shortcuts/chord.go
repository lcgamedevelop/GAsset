package shortcuts

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

type shortcutModifiers uint8

const (
	shortcutPrimary shortcutModifiers = 1 << iota
	shortcutControl
	shortcutAlt
	shortcutShift
)

type Chord struct {
	modifiers shortcutModifiers
	Key       ui.Key
}

var modifierNames = []struct {
	mask shortcutModifiers
	name string
	mac  string
}{
	{shortcutControl, "Control", "⌃"},
	{shortcutAlt, "Alt", "⌥"},
	{shortcutShift, "Shift", "⇧"},
	{shortcutPrimary, "Primary", "⌘"},
}

type keyName struct{ code, label string }

var keyNames = func() map[ui.Key]keyName {
	names := map[ui.Key]keyName{
		ui.KeyUp: {"ArrowUp", "↑"}, ui.KeyDown: {"ArrowDown", "↓"},
		ui.KeyLeft: {"ArrowLeft", "←"}, ui.KeyRight: {"ArrowRight", "→"},
		ui.KeyEnter: {"Enter", "Enter"}, ui.KeyEscape: {"Escape", "Esc"},
		ui.KeyBackspace: {"Backspace", "Backspace"}, ui.KeyDelete: {"Delete", "Delete"},
		ui.KeyInsert: {"Insert", "Insert"}, ui.KeyPageUp: {"PageUp", "Page Up"},
		ui.KeyPageDown: {"PageDown", "Page Down"}, ui.KeyHome: {"Home", "Home"}, ui.KeyEnd: {"End", "End"},
		ui.KeySpace: {"Space", "Space"}, ui.KeyTab: {"Tab", "Tab"}, ui.KeyContextMenu: {"ContextMenu", "Menu"},
		ui.KeyComma: {"Comma", ","}, ui.KeyPeriod: {"Period", "."}, ui.KeySlash: {"Slash", "/"},
		ui.KeySemicolon: {"Semicolon", ";"}, ui.KeyQuote: {"Quote", "'"},
		ui.KeyBackslash: {"Backslash", "\\"}, ui.KeyBackquote: {"Backquote", "`"},
		ui.KeyBracketLeft: {"BracketLeft", "["}, ui.KeyBracketRight: {"BracketRight", "]"},
		ui.KeyEqual: {"Equal", "="}, ui.KeyMinus: {"Minus", "−"},
	}
	for key := ui.KeyA; key <= ui.KeyZ; key++ {
		letter := string(rune('A' + key - ui.KeyA))
		names[key] = keyName{"Key" + letter, letter}
	}
	for key := ui.Key0; key <= ui.Key9; key++ {
		digit := string(rune('0' + key - ui.Key0))
		names[key] = keyName{"Digit" + digit, digit}
	}
	for key := ui.KeyF1; key <= ui.KeyF12; key++ {
		label := "F" + strconv.Itoa(int(key-ui.KeyF1)+1)
		names[key] = keyName{label, label}
	}
	return names
}()

var keysByCode = func() map[string]ui.Key {
	codes := make(map[string]ui.Key, len(keyNames))
	for key, name := range keyNames {
		codes[name.code] = key
	}
	return codes
}()

func keys(modifiers shortcutModifiers, values ...ui.Key) []Chord {
	chords := make([]Chord, len(values))
	for i, key := range values {
		chords[i] = Chord{modifiers, key}
	}
	return chords
}

func (chord Chord) Code() string { return keyNames[chord.Key].code }

func (chord Chord) String() string {
	if chord.Key == 0 {
		return ""
	}
	var result strings.Builder
	for _, flag := range modifierNames {
		if chord.modifiers&flag.mask != 0 {
			result.WriteString(flag.name + "+")
		}
	}
	return result.String() + chord.Code()
}

func parseChord(value string) (Chord, error) {
	if value == "" {
		return Chord{}, nil
	}
	parts := strings.Split(value, "+")
	chord := Chord{Key: keysByCode[parts[len(parts)-1]]}
	if chord.Key == 0 {
		return Chord{}, fmt.Errorf("unsupported shortcut key %q", parts[len(parts)-1])
	}
	for _, part := range parts[:len(parts)-1] {
		var bit shortcutModifiers
		for _, flag := range modifierNames {
			if part == flag.name {
				bit = flag.mask
				break
			}
		}
		if bit == 0 || chord.modifiers&bit != 0 {
			return Chord{}, fmt.Errorf("invalid shortcut modifier %q", part)
		}
		chord.modifiers |= bit
	}
	if runtime.GOOS != "darwin" && chord.modifiers&shortcutControl != 0 {
		chord.modifiers = chord.modifiers&^shortcutControl | shortcutPrimary
	}
	return chord, nil
}

func FromInput(mods ui.Modifiers, key ui.Key) (Chord, bool) {
	if _, ok := keyNames[key]; !ok || mods&^(ui.Cmd|ui.Ctrl|ui.Alt|ui.Shift) != 0 {
		return Chord{}, false
	}
	chord := Chord{Key: key}
	for _, flag := range []struct {
		mask shortcutModifiers
		mod  ui.Modifiers
	}{{shortcutPrimary, ui.Cmd}, {shortcutControl, ui.Ctrl}, {shortcutAlt, ui.Alt}, {shortcutShift, ui.Shift}} {
		if mods&flag.mod != 0 {
			chord.modifiers |= flag.mask
		}
	}
	if runtime.GOOS != "darwin" {
		chord.modifiers &^= shortcutControl
	}
	return chord, true
}

func (chord Chord) Modifiers() ui.Modifiers {
	var mods ui.Modifiers
	for _, flag := range []struct {
		mask shortcutModifiers
		mod  ui.Modifiers
	}{{shortcutPrimary, ui.Cmd}, {shortcutControl, ui.Ctrl}, {shortcutAlt, ui.Alt}, {shortcutShift, ui.Shift}} {
		if chord.modifiers&flag.mask != 0 {
			mods |= flag.mod
		}
	}
	return mods
}

func (chord Chord) Matches(mods ui.Modifiers, key ui.Key) bool {
	return chord.Key != 0 && chord.Key == key && chord.Modifiers() == mods
}

func (chord Chord) Label() string {
	if chord.Key == 0 {
		return ""
	}
	mac := runtime.GOOS == "darwin"
	var result strings.Builder
	if !mac && chord.Modifiers()&ui.Ctrl != 0 {
		result.WriteString("Ctrl+")
	}
	for _, flag := range modifierNames {
		if chord.modifiers&flag.mask == 0 {
			continue
		}
		if mac {
			result.WriteString(flag.mac)
		} else if flag.mask == shortcutAlt || flag.mask == shortcutShift {
			result.WriteString(flag.name + "+")
		}
	}
	if mac && chord.Key == ui.KeyEnter {
		return result.String() + "Return"
	}
	if mac && chord.Key == ui.KeyBackspace {
		return result.String() + "⌫"
	}
	return result.String() + keyNames[chord.Key].label
}

func (chord Chord) EditsText() bool {
	mods := chord.Modifiers()
	if chord.Key == ui.KeyContextMenu || chord.Key == ui.KeyF10 && mods == ui.Shift {
		return true
	}
	if chord.Key >= ui.KeyF1 && chord.Key <= ui.KeyF12 || chord.Key == ui.KeyEscape || chord.Key == ui.KeyTab {
		return false
	}
	if mods&^(ui.Shift|ui.Alt) == 0 {
		return true
	}
	if mods&ui.Cmd != 0 && mods&^(ui.Cmd|ui.Shift) == 0 {
		switch chord.Key {
		case ui.KeyA, ui.KeyC, ui.KeyV, ui.KeyX, ui.KeyY, ui.KeyZ, ui.KeyBackspace, ui.KeyDelete,
			ui.KeyHome, ui.KeyEnd, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight:
			return true
		}
	}
	if runtime.GOOS == "darwin" && mods == ui.Ctrl {
		switch chord.Key {
		case ui.KeyA, ui.KeyB, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyH, ui.KeyK, ui.KeyN, ui.KeyP, ui.KeyT, ui.KeyU, ui.KeyW:
			return true
		}
	}
	return false
}
