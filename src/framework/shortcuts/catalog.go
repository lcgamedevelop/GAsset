// Package shortcuts owns desktop action IDs, default bindings and shortcut validation.
package shortcuts

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

type Command struct {
	ID          string
	defaultKeys []Chord
	macKeys     []Chord
}

var Groups = []struct {
	ID       string
	Commands []Command
}{
	{"selection", []Command{
		{"move", keys(0, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight), nil},
		{"ends", keys(0, ui.KeyHome, ui.KeyEnd), nil},
		{"page", keys(0, ui.KeyPageUp, ui.KeyPageDown), nil},
		{"range", keys(shortcutShift, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown), nil},
		{"move_cursor", keys(shortcutControl, ui.KeyUp, ui.KeyDown), keys(shortcutAlt, ui.KeyUp, ui.KeyDown)},
		{"toggle_selection", keys(shortcutControl, ui.KeySpace), keys(shortcutPrimary|shortcutShift, ui.KeySpace)},
		{"select_all", keys(shortcutPrimary, ui.KeyA), nil},
	}},
	{"files", []Command{
		{"open", keys(0, ui.KeyEnter), keys(shortcutPrimary, ui.KeyO, ui.KeyDown)},
		{"preview", keys(0, ui.KeySpace), nil},
		{"rename", keys(0, ui.KeyF2), keys(0, ui.KeyEnter)},
		{"copy", keys(shortcutPrimary, ui.KeyC), nil},
		{"cut", keys(shortcutPrimary, ui.KeyX), nil},
		{"paste", keys(shortcutPrimary, ui.KeyV), nil},
		{"delete", keys(0, ui.KeyDelete), keys(shortcutPrimary, ui.KeyBackspace)},
		{"new_folder", keys(shortcutPrimary|shortcutShift, ui.KeyN), nil},
		{"copy_path", keys(shortcutPrimary|shortcutShift, ui.KeyC), keys(shortcutPrimary|shortcutAlt, ui.KeyC)},
		{"undo_file", keys(shortcutPrimary, ui.KeyZ), nil},
	}},
	{"browsing", []Command{
		{"search", keys(shortcutPrimary, ui.KeyF), nil},
		{"path", keys(shortcutPrimary, ui.KeyL), nil},
		{"filter", keys(shortcutPrimary|shortcutShift, ui.KeyF), nil},
		{"back", keys(shortcutAlt, ui.KeyLeft), keys(shortcutPrimary, ui.KeyBracketLeft)},
		{"forward", keys(shortcutAlt, ui.KeyRight), keys(shortcutPrimary, ui.KeyBracketRight)},
		{"parent", keys(shortcutAlt, ui.KeyUp), keys(shortcutPrimary, ui.KeyUp)},
		{"refresh", keys(0, ui.KeyF5), keys(shortcutPrimary, ui.KeyR)},
		{"clear_search", keys(0, ui.KeyEscape), nil},
		{"complete_path", keys(0, ui.KeyTab), nil},
	}},
	{"app", []Command{
		{"settings", keys(shortcutPrimary, ui.KeyComma), nil},
		{"focus_next", keys(0, ui.KeyF6), nil},
		{"focus_previous", keys(shortcutShift, ui.KeyF6), nil},
		{"terminal", keys(shortcutControl, ui.KeyBackquote), nil},
		{"tasks", keys(shortcutPrimary|shortcutShift, ui.KeyJ), nil},
	}},
	{"controls", []Command{
		{"focus_control", append(keys(0, ui.KeyTab), keys(shortcutShift, ui.KeyTab)...), nil},
		{"menu_navigation", keys(0, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight), nil},
		{"activate", keys(0, ui.KeyEnter, ui.KeySpace), nil},
		{"context_menu", append(keys(shortcutShift, ui.KeyF10), keys(0, ui.KeyContextMenu)...), keys(shortcutShift, ui.KeyF10)},
		{"dismiss", keys(0, ui.KeyEscape), nil},
	}},
	{"viewer", []Command{
		{"previous_item", keys(0, ui.KeyLeft), nil},
		{"next_item", keys(0, ui.KeyRight), nil},
		{"return_to_files", keys(0, ui.KeyEscape), nil},
		{"zoom_in", keys(shortcutPrimary, ui.KeyEqual), nil},
		{"zoom_out", keys(shortcutPrimary, ui.KeyMinus), nil},
		{"fit", append(keys(shortcutPrimary, ui.Key0), keys(0, ui.KeyF)...), nil},
		{"actual_size", keys(0, ui.Key1), nil},
		{"find_in_preview", keys(shortcutPrimary, ui.KeyF), nil},
	}},
}

var shortcutsByID = func() map[string]Command {
	bindings := make(map[string]Command)
	for _, group := range Groups {
		for _, command := range group.Commands {
			bindings[command.ID] = command
		}
	}
	return bindings
}()

func (command Command) Defaults() []Chord {
	if runtime.GOOS == "darwin" && command.macKeys != nil {
		return command.macKeys
	}
	return command.defaultKeys
}

func (command Command) Editable() bool {
	switch command.ID {
	case "focus_control", "menu_navigation", "activate", "dismiss":
		return false
	default:
		return true
	}
}

// Directional bindings keep their original position even when one is cleared.
func (command Command) Directional() bool {
	switch command.ID {
	case "move", "ends", "page", "range", "move_cursor":
		return true
	default:
		return false
	}
}

func Lookup(id string) (Command, bool) {
	command, ok := shortcutsByID[id]
	return command, ok
}

type focusScope uint16

const (
	fileResults focusScope = 1 << iota
	fileSearch
	pathEditor
	workspace
	terminal
	viewer
	settings
	fileWindow = fileResults | fileSearch | pathEditor | workspace
)

func (command Command) scope() focusScope {
	switch command.ID {
	case "settings", "tasks":
		return fileWindow | viewer | settings
	case "focus_next", "focus_previous", "terminal":
		return fileWindow | terminal
	case "search", "path", "filter":
		return fileWindow
	case "clear_search":
		return fileResults | fileSearch
	case "complete_path":
		return pathEditor
	case "previous_item", "next_item", "return_to_files", "zoom_in", "zoom_out", "fit", "actual_size", "find_in_preview":
		return viewer
	default:
		return fileResults
	}
}
