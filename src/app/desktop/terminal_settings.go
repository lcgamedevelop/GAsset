package desktop

import (
	"runtime"
	"strconv"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func (d *Desktop) terminalSettingsFields(c *ui.Context) []settingField {
	state := &d.pluginUI.settings
	saved := state.values
	value := saved
	settings := &value.Terminal
	disabled := state.busy || state.err != nil

	shells := []string{"default", "bash", "zsh", "sh"}
	fonts := []string{"system", "dejavu"}
	switch runtime.GOOS {
	case "windows":
		shells = []string{"default", "pwsh", "powershell", "cmd"}
		fonts = []string{"system", "cascadia", "consolas"}
	case "darwin":
		fonts = []string{"system", "menlo"}
	}

	return []settingField{
		{"terminal.position", func() {
			settingChoice(c, settings.Position, "terminal.position.", "terminal.position",
				[]string{preferences.TerminalBelow, preferences.TerminalRight}, disabled,
				func(id string) { settings.Position = id; d.updateSettings(saved, value) })
		}},
		{"terminal.shell", func() {
			settingChoice(c, settings.Shell, "terminal.shell.", "terminal.shell", shells, disabled,
				func(id string) { settings.Shell = id; d.updateSettings(saved, value) })
		}},
		{"terminal.directory", func() {
			settingChoice(c, settings.Directory, "terminal.directory.", "terminal.directory",
				[]string{"workspace", "home"}, disabled,
				func(id string) { settings.Directory = id; d.updateSettings(saved, value) })
		}},
		{"terminal.theme", func() {
			settingChoice(c, settings.Theme, "terminal.theme.", "terminal.theme", []string{"window", "light", "dark"}, disabled,
				func(id string) { settings.Theme = id; d.updateSettings(saved, value) })
		}},
		{"terminal.font", func() {
			settingChoice(c, settings.Font, "terminal.font.", "terminal.font", fonts, disabled,
				func(id string) { settings.Font = id; d.updateSettings(saved, value) })
		}},
		{"terminal.fontSize", func() {
			terminalNumberChoice(c, "terminal.fontSize", " DIP", settings.FontSize, []int{8, 10, 11, 12, 13, 14, 16, 18, 20, 24, 28, 32}, disabled,
				func(size int) { settings.FontSize = size; d.updateSettings(saved, value) })
		}},
		{"terminal.lineHeight", func() {
			terminalNumberChoice(c, "terminal.lineHeight", "%", settings.LineHeight, []int{100, 110, 120, 130, 140, 150, 160}, disabled,
				func(height int) { settings.LineHeight = height; d.updateSettings(saved, value) })
		}},
		{"terminal.cellWidth", func() {
			terminalNumberChoice(c, "terminal.cellWidth", "%", settings.CellWidth, []int{100, 105, 110, 120, 130, 140}, disabled,
				func(width int) { settings.CellWidth = width; d.updateSettings(saved, value) })
		}},
		{"terminal.scrollSpeed", func() {
			terminalNumberChoice(c, "terminal.scrollSpeed", "%", settings.ScrollSpeed, []int{50, 75, 100, 125, 150, 200, 250, 300}, disabled,
				func(speed int) { settings.ScrollSpeed = speed; d.updateSettings(saved, value) })
		}},
		{"terminal.copySelect", func() {
			settingsSwitch(c.Key("terminal-copy-select"), &settings.CopySelect).Disabled(disabled).
				Label(settingsLabel(c, "setting.terminal.copySelect")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"terminal.cursor", func() {
			settingChoice(c, settings.Cursor, "terminal.cursor.", "terminal.cursor", []string{"block", "bar", "underline"}, disabled,
				func(id string) { settings.Cursor = id; d.updateSettings(saved, value) })
		}},
		{"terminal.blink", func() {
			settingsSwitch(c.Key("terminal-blink"), &settings.Blink).Disabled(disabled).
				Label(settingsLabel(c, "setting.terminal.blink")).OnChange(func() { d.updateSettings(saved, value) })
		}},
		{"terminal.scrollback", func() {
			terminalNumberChoice(c, "terminal.scrollback", " MiB", settings.Scrollback, []int{0, 2, 5, 10, 20, 32, 64}, disabled,
				func(size int) { settings.Scrollback = size; d.updateSettings(saved, value) })
		}},
	}
}

func terminalNumberChoice(c *ui.Context, key, unit string, selected int, choices []int, disabled bool, choose func(int)) {
	settingsChoiceButton(c, key, strconv.Itoa(selected)+unit, disabled, func(menu *ui.Menu) {
		for _, choice := range choices {
			if menu.Item(strconv.Itoa(choice) + unit).Checked(selected == choice).Chosen() {
				choose(choice)
			}
		}
	})
}

func terminalLaunchOptions(settings preferences.Terminal) terminal.Options {
	options := terminal.Options{
		Font: terminalFont(settings), Theme: terminalTheme(settings.Theme),
		ScrollMultiplier: terminalScrollSpeed(settings.ScrollSpeed), CopyOnSelect: terminalCopySelect(settings.CopySelect),
		NoBlink: !settings.Blink, Scrollback: settings.Scrollback << 20,
	}
	if settings.Scrollback == 0 {
		options.Scrollback = -1
	}
	switch settings.Shell {
	case "pwsh", "powershell":
		options.Command = []string{settings.Shell + ".exe", "-NoLogo"}
	case "cmd":
		options.Command = []string{"cmd.exe"}
	case "bash", "zsh", "sh":
		options.Command = []string{settings.Shell, "-l"}
	}
	switch settings.Cursor {
	case "bar":
		options.Cursor = terminal.CursorBar
	case "underline":
		options.Cursor = terminal.CursorUnderline
	default:
		options.Cursor = terminal.CursorBlock
	}
	return options
}

func terminalFont(settings preferences.Terminal) terminal.Font {
	families := map[string]string{
		"cascadia": "Cascadia Mono, monospace",
		"consolas": "Consolas, monospace",
		"menlo":    "Menlo, monospace",
		"dejavu":   "DejaVu Sans Mono, monospace",
	}
	return terminal.Font{
		Family: families[settings.Font], Size: float32(settings.FontSize),
		LineHeight: float32(settings.LineHeight) / 100, CellWidth: float32(settings.CellWidth) / 100,
	}
}

func terminalTheme(theme string) *terminal.Theme {
	switch theme {
	case "dark":
		return terminal.DarkTheme()
	case "light":
		return terminal.LightTheme()
	default:
		return nil
	}
}

func terminalScrollSpeed(percent int) terminal.ScrollMultiplier {
	scale := float32(percent) / 100
	return terminal.ScrollMultiplier{Precision: scale, Discrete: 3 * scale}
}

func terminalCopySelect(enabled bool) terminal.CopyOnSelect {
	if enabled {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

func applyTerminalAppearance(term *terminal.Terminal, old, current preferences.Terminal) {
	if old.Font != current.Font || old.FontSize != current.FontSize ||
		old.LineHeight != current.LineHeight || old.CellWidth != current.CellWidth {
		term.SetFont(terminalFont(current))
	}
	if old.Theme != current.Theme {
		term.SetTheme(terminalTheme(current.Theme), nil)
	}
	if old.ScrollSpeed != current.ScrollSpeed {
		term.SetScrollMultiplier(terminalScrollSpeed(current.ScrollSpeed))
	}
	if old.CopySelect != current.CopySelect {
		term.SetCopyOnSelect(terminalCopySelect(current.CopySelect))
	}
}
