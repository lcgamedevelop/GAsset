package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type desktopPalette struct {
	window, sidebar, surface, raised       ui.Color
	text, muted, disabled, border, divider ui.Color
	hover, selected, focus                 ui.Color
	action, actionText, track              ui.Color
}

func paletteColor(rgb uint32) ui.Color {
	return ui.RGBA(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb), 255)
}

func nativePalette(value preferences.Palette) desktopPalette {
	color := func(role int) ui.Color {
		return paletteColor(value.Colors[role])
	}
	return desktopPalette{
		window: color(preferences.PaletteWindow), sidebar: color(preferences.PaletteSidebar),
		surface: color(preferences.PaletteSurface), raised: color(preferences.PaletteRaised),
		text: color(preferences.PaletteText), muted: color(preferences.PaletteTextMuted),
		disabled: color(preferences.PaletteTextDisabled), border: color(preferences.PaletteControlBorder),
		divider: color(preferences.PaletteDivider), hover: color(preferences.PaletteHover),
		selected: color(preferences.PaletteSelected), focus: color(preferences.PaletteFocus),
		action: color(preferences.PaletteAction), actionText: color(preferences.PaletteActionText),
		track: color(preferences.PaletteTrack),
	}
}

type paletteFrameKey struct{}

// Popup and control builders share the window roles, including those without a MyGo theme field.
func paletteFrame(c *ui.Context) *desktopPalette {
	return ui.Local(c.Root(), paletteFrameKey{}, func() desktopPalette { return desktopPalette{} })
}

func paletteColors(c *ui.Context) desktopPalette {
	if value := paletteFrame(c); value != nil && value.window.A != 0 {
		return *value
	}
	return nativePalette(preferences.DefaultPalette(c.Theme().Dark))
}

func (d *Desktop) palette(dark bool) preferences.Palette {
	if dark && d.palettes.dark.ID != "" {
		return d.palettes.dark
	}
	if !dark && d.palettes.light.ID != "" {
		return d.palettes.light
	}
	return preferences.DefaultPalette(dark)
}

func (d *Desktop) colors(dark bool) desktopPalette {
	return nativePalette(d.palette(dark))
}

func graphiteTheme(base *ui.Theme) ui.Theme {
	return applyPalette(base, nativePalette(preferences.DefaultPalette(base.Dark)))
}

func applyPalette(base *ui.Theme, colors desktopPalette) ui.Theme {
	theme := *base
	theme.Background, theme.Surface = colors.window, colors.surface
	theme.SurfaceHover, theme.SurfacePressed = colors.hover, colors.selected
	theme.Text, theme.TextMuted, theme.Border = colors.text, colors.muted, colors.border
	theme.Accent, theme.InactiveAccent = colors.action, colors.action
	theme.AccentText, theme.Focus, theme.Selection = colors.actionText, colors.focus, colors.selected
	theme.AccentHover = colors.action.Mix(colors.focus, 0.12)
	theme.AccentPressed = colors.action.Mix(colors.focus, 0.24)
	theme.Scrollbar = colors.track
	theme.FontSize = 13
	theme.Spacing, theme.Radius = 4, 4
	theme.FocusRingWidth, theme.FocusRingOffset = 2, 2
	return theme
}

func shellDividerTheme(base *ui.Theme, divider ui.Color) ui.Theme {
	theme := *base
	theme.Border = divider
	return theme
}
