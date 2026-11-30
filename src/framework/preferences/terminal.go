package preferences

import (
	"fmt"
	"slices"
)

const (
	TerminalBelow = "below"
	TerminalRight = "right"
)

type Terminal struct {
	Position    string `json:"position"`
	Shell       string `json:"shell"`
	Directory   string `json:"directory"`
	Theme       string `json:"theme"`
	Font        string `json:"font"`
	FontSize    int    `json:"fontSize"`
	LineHeight  int    `json:"lineHeight"`
	CellWidth   int    `json:"cellWidth"`
	ScrollSpeed int    `json:"scrollSpeed"`
	CopySelect  bool   `json:"copySelect"`
	Cursor      string `json:"cursor"`
	Blink       bool   `json:"blink"`
	Scrollback  int    `json:"scrollbackMiB"`
}

func defaultTerminal() Terminal {
	return Terminal{
		Position: TerminalBelow, Shell: "default", Directory: "workspace",
		Theme: "window", Font: "system", FontSize: 13, LineHeight: 100, CellWidth: 100,
		ScrollSpeed: 100, Cursor: "block", Blink: true, Scrollback: 10,
	}
}

func (value Terminal) validate() error {
	for _, field := range []struct {
		name, value string
		choices     []string
	}{
		{"position", value.Position, []string{TerminalBelow, TerminalRight}},
		{"shell", value.Shell, []string{"default", "pwsh", "powershell", "cmd", "bash", "zsh", "sh"}},
		{"directory", value.Directory, []string{"workspace", "home"}},
		{"theme", value.Theme, []string{"window", "light", "dark"}},
		{"font", value.Font, []string{"system", "cascadia", "consolas", "menlo", "dejavu"}},
		{"cursor", value.Cursor, []string{"block", "bar", "underline"}},
	} {
		if !slices.Contains(field.choices, field.value) {
			return fmt.Errorf("unknown terminal %s %q", field.name, field.value)
		}
	}
	for _, field := range []struct {
		name                string
		value, lower, upper int
	}{
		{"font size", value.FontSize, 8, 32},
		{"line height", value.LineHeight, 100, 160},
		{"column width", value.CellWidth, 100, 140},
		{"scroll speed", value.ScrollSpeed, 50, 300},
		{"scrollback", value.Scrollback, 0, 64},
	} {
		if field.value < field.lower || field.value > field.upper {
			return fmt.Errorf("terminal %s is outside %d–%d", field.name, field.lower, field.upper)
		}
	}
	return nil
}
