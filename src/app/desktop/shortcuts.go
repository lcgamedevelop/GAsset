package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

type shortcutFrameKey struct{}

func shortcutFrame(c *ui.Context) **shortcuts.Overrides {
	return ui.Local(c.Root(), shortcutFrameKey{}, func() *shortcuts.Overrides { return nil })
}

func currentChords(c *ui.Context, id string) []shortcuts.Chord {
	var bindings *shortcuts.Overrides
	if c != nil {
		if frame := shortcutFrame(c); frame != nil {
			bindings = *frame
		}
	}
	return bindings.Chords(id)
}

func shortcutText(chords []shortcuts.Chord) string {
	var labels []string
	for _, chord := range chords {
		if label := chord.Label(); label != "" {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, " / ")
}

func bindShortcut(c *ui.Context, id string, run func()) {
	if run == nil {
		return
	}
	for _, chord := range currentChords(c, id) {
		if chord.Key != 0 && (!c.FocusTakesText() || !chord.EditsText()) {
			c.OnWindowShortcut(chord.Modifiers(), chord.Key, run)
		}
	}
}

func bindFocusedShortcut(c *ui.Context, element ui.Element, id string, run func()) ui.Element {
	for _, chord := range currentChords(c, id) {
		if chord.Key != 0 && run != nil {
			element.OnShortcut(chord.Modifiers(), chord.Key, run)
		}
	}
	return element
}

func shortcutMenuItem(c *ui.Context, item *ui.MenuItem, id string) *ui.MenuItem {
	for _, chord := range currentChords(c, id) {
		if chord.Key != 0 {
			return item.Shortcut(chord.Modifiers(), chord.Key)
		}
	}
	return item
}

func shortcutTooltip(c *ui.Context, button ui.Element, label, id string) ui.Element {
	for _, chord := range currentChords(c, id) {
		if chord.Key != 0 {
			return button.Tooltip(label+" · "+chord.Label()).KeyShortcuts(chord.Modifiers(), chord.Key)
		}
	}
	return button
}

func matchesShortcut(chords []shortcuts.Chord, mods ui.Modifiers, key ui.Key) bool {
	for _, chord := range chords {
		if chord.Matches(mods, key) {
			return true
		}
	}
	return false
}
