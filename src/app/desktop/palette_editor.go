package desktop

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

var paletteEditorRoles = preferences.PaletteRoleNames()

const paletteFormWidth = 360
const palettePreviewWidth = 332

const (
	paletteName       = 0
	paletteHue        = 1
	paletteSaturation = 2
	paletteFirstRole  = 3
	paletteFieldCount = 18
)

type paletteDraft struct {
	sourceID, id             string
	revision                 uint64
	err                      error
	original                 preferences.PaletteProfile
	initial, fields, checked [paletteFieldCount]string
	preview                  preferences.PalettePreview
	validationErr            error
	invalidField             int
	hasChecked               bool
}

func newPaletteDraft(profile preferences.PaletteProfile, id, name string, revision uint64) *paletteDraft {
	draft := &paletteDraft{sourceID: profile.ID, id: id, revision: revision, original: profile}
	draft.original.Name = name
	draft.fields[paletteName] = name
	draft.fields[paletteHue] = strconv.FormatFloat(profile.Tone.Hue, 'f', -1, 64)
	percent := func(value float64) string {
		return strconv.FormatFloat(math.Round(value*1000)/10, 'f', -1, 64)
	}
	draft.fields[paletteSaturation] = percent(profile.Tone.Saturation)
	for index, role := range paletteEditorRoles {
		draft.fields[paletteFirstRole+index] = percent(profile.Lightness[role])
	}
	draft.initial = draft.fields
	return draft
}

func (draft *paletteDraft) dirty() bool {
	return draft.fields != draft.initial
}

func (draft *paletteDraft) profile() (preferences.PaletteProfile, bool) {
	profile, invalid := draft.parse()
	return profile, invalid < 0
}

func (draft *paletteDraft) parse() (preferences.PaletteProfile, int) {
	profile := draft.original
	profile.ID = draft.id
	profile.Lightness = maps.Clone(profile.Lightness)
	profile.Name = strings.TrimSpace(draft.fields[paletteName])
	if profile.Name == "" || len(profile.Name) > 80 {
		return profile, paletteName
	}
	for index := paletteHue; index < len(draft.fields); index++ {
		if draft.fields[index] == draft.initial[index] {
			continue
		}
		limit := 100.0
		switch index {
		case paletteHue:
			limit = 360
		case paletteSaturation:
			limit = 20
		}
		value, valid := parsePaletteDecimal(draft.fields[index], limit)
		if !valid {
			return profile, index
		}
		switch index {
		case paletteHue:
			profile.Tone.Hue = value
		case paletteSaturation:
			profile.Tone.Saturation = value / 100
		default:
			profile.Lightness[paletteEditorRoles[index-paletteFirstRole]] = value / 100
		}
	}
	return profile, -1
}

func parsePaletteDecimal(input string, limit float64) (float64, bool) {
	input = strings.TrimSpace(input)
	decimal := false
	for _, character := range input {
		if character >= '0' && character <= '9' {
			continue
		}
		if (character != '.' && character != ',') || decimal {
			return 0, false
		}
		decimal = true
	}
	if input == "" || input[0] == '.' || input[0] == ',' {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.Replace(input, ",", ".", 1), 64)
	return value, err == nil && value <= limit
}

func (draft *paletteDraft) updatePreview() {
	if draft.hasChecked && draft.fields == draft.checked {
		return
	}
	draft.checked, draft.hasChecked = draft.fields, true
	profile, invalid := draft.parse()
	draft.invalidField = invalid
	if invalid < 0 {
		draft.preview, draft.validationErr = preferences.PreviewPalette(profile)
	}
}

func (d *Desktop) paletteEditor(c *ui.Context) {
	draft := d.palettes.editor
	draft.updatePreview()
	scale := settingsScale(c)
	title := "theme.copy_title"
	if draft.id != "" {
		title = "theme.edit_title"
	}
	ui.Column(c.Key("theme-editor")).FillWidth().Padding(12, 4).Gap(8).Children(func() {
		ui.Text(c, appLabel(c, title)).MinWidth(0).Wrap().FontSize(15 * scale)
		ui.Text(c, appLabel(c, "theme.mode_hint."+draft.original.Mode)).
			FontSize(12 * scale).TextColor(c.Theme().TextMuted).Wrap()
		width, _ := c.Size()
		contentWidth := settingsContentWidth(c) - 8
		formWidth := min(paletteFormWidth*scale, contentWidth)
		if width < 1030 || contentWidth < paletteFormWidth*scale+palettePreviewWidth+24 {
			ui.Column(c).FillWidth().Gap(24).Children(func() {
				d.paletteDraftPreview(c, draft)
				d.paletteDraftForm(c, draft, formWidth)
			})
		} else {
			ui.Row(c).FillWidth().Gap(24).AlignItems(ui.Start).Children(func() {
				d.paletteDraftForm(c, draft, contentWidth-palettePreviewWidth-24)
				d.paletteDraftPreview(c, draft)
			})
		}
	})
}

func (d *Desktop) paletteDraftForm(c *ui.Context, draft *paletteDraft, width float32) {
	scale := settingsScale(c)
	preview := nativePalette(draft.preview.Palette)
	disabled := d.palettes.writeDone != nil
	input := func(index int, key, label, unit string, width float32) {
		element := ui.TextInput(c.Key("theme-input-"+key), &draft.fields[index]).Label(label).
			Width(width).MinWidth(64).Height(30).Disabled(disabled).
			OnChange(func() { draft.err = nil })
		if index == paletteName {
			element.AutoFocus()
		}
		if draft.invalidField == index {
			element.Border(1, c.Theme().Danger)
		}
		if unit != "" {
			ui.Text(c, unit).Width(16).TextColor(c.Theme().TextMuted)
		}
	}
	row := func(index int, key, unit string, width float32) {
		label := appLabel(c, "theme.field."+key)
		ui.Row(c.Key(key)).FillWidth().MinHeight(30).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).Width(148 * scale).MinWidth(0).Wrap()
			input(index, key, label, unit, width)
		})
	}
	ui.Column(c.Key("theme-editor-form")).Width(width).MinWidth(0).ClipX().Gap(8).Children(func() {
		row(paletteName, "name", "", 188)
		row(paletteHue, "hue", "°", 96)
		row(paletteSaturation, "saturation", "%", 96)
		ui.Text(c, appLabel(c, "theme.low_saturation")).FontSize(12 * scale).
			TextColor(c.Theme().TextMuted).Wrap()
		ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, appLabel(c, "theme.roles")).Width(148 * scale).MinWidth(0).Wrap()
			ui.Text(c, appLabel(c, "theme.lightness")).FontSize(12 * scale).TextColor(c.Theme().TextMuted)
		})
		for index, role := range paletteEditorRoles {
			label := appLabel(c, "theme.role."+role)
			ui.Row(c.Key(role)).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, label).Width(148 * scale).MinWidth(0).Wrap()
				input(paletteFirstRole+index, role, label, "%", 96)
				if draft.preview.Palette.Mode != "" {
					color := paletteColor(draft.preview.Palette.Colors[index])
					ui.Box(c.Key("theme-swatch-"+role)).Size(52, 22).Radius(4).Background(color).Border(1, preview.border)
				}
			})
			ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
		}
	})
}

func (d *Desktop) paletteDraftPreview(c *ui.Context, draft *paletteDraft) {
	scale := settingsScale(c)
	ui.Column(c.Key("theme-editor-preview")).Width(palettePreviewWidth).MinWidth(0).Gap(8).Children(func() {
		ui.Text(c, appLabel(c, "theme.preview")).FontSize(15 * scale)
		if draft.preview.Palette.Mode != "" {
			drawPaletteSample(c, nativePalette(draft.preview.Palette))
		}
		ui.Text(c, appLabel(c, "theme.draft_only")).FontSize(12 * scale).TextColor(c.Theme().TextMuted).Wrap()

		status, color := appLabel(c, "theme.valid"), c.Theme().TextMuted
		switch {
		case draft.invalidField == paletteName:
			status, color = appLabel(c, "theme.invalid_name"), c.Theme().Danger
		case draft.invalidField >= 0:
			status, color = appLabel(c, "theme.invalid_number"), c.Theme().Danger
		case draft.validationErr != nil:
			status, color = draft.validationErr.Error(), c.Theme().Danger
		case !draft.preview.NameValid:
			status, color = appLabel(c, "theme.invalid_name"), c.Theme().Danger
		case len(draft.preview.Failures) != 0:
			failure := draft.preview.Failures[0]
			status = fmt.Sprintf("%s / %s · %.2f:1 · %s %g:1",
				appLabel(c, "theme.role."+failure.Foreground), appLabel(c, "theme.role."+failure.Background),
				failure.Ratio, appLabel(c, "theme.minimum"), failure.Minimum)
			color = c.Theme().Danger
		}
		ui.Text(c.Key("theme-preview-status"), status).TextColor(color).Wrap()
		switch {
		case draft.revision != d.palettes.values.Revision:
			ui.Text(c, appLabel(c, "theme.conflict")).TextColor(c.Theme().Danger).Wrap()
			settingsButton(c.Key("theme-reload"), appLabel(c, "theme.reload")).Disabled(d.palettes.writeDone != nil).
				OnClick(d.reloadPaletteEditor)
		case draft.err != nil:
			ui.Text(c, draft.err.Error()).TextColor(c.Theme().Danger).Wrap()
		}
	})
}

func drawPaletteSample(c *ui.Context, colors desktopPalette) {
	const width, height = 324, 222
	title := appLabel(c, "theme.preview")
	files := appLabel(c, "theme.example.files")
	action := appLabel(c, "theme.example.apply")
	search := appLabel(c, "theme.example.input")
	examples := []struct{ name, state string }{
		{"Materials", appLabel(c, "theme.example.normal")},
		{"Editor", appLabel(c, "theme.example.hover")},
		{"Readme.md", appLabel(c, "theme.example.selected")},
		{"Scenes", appLabel(c, "theme.example.focus")},
	}
	ui.Box(c.Key("theme-preview-canvas")).Size(width, height).MinWidth(0).Role(ui.RoleImage).Label(title).
		Draw(func(p *ui.Painter, rect ui.Rect) {
			fill := func(x, y, w, h float32, color ui.Color, radius float32) {
				p.Fill(ui.Rect{X: rect.X + x, Y: rect.Y + y, W: w, H: h}, color, radius)
			}
			label := func(x, y, w float32, value string, color ui.Color) {
				textRect := ui.Rect{X: rect.X + x, Y: rect.Y + y, W: w, H: 20}
				p.Clip(textRect, 0, func() { p.Text(textRect.X, textRect.Y, value, 13, color) })
			}
			p.Clip(rect, 6, func() {
				fill(0, 0, width, height, colors.border, 6)
				fill(1, 1, width-2, height-2, colors.window, 4)
				fill(1, 1, 65, height-2, colors.sidebar, 0)
				fill(66, 2, 1, height-4, colors.divider, 0)
				fill(6, 37, 54, 25, colors.selected, 4)
				fill(8, 41, 2, 17, colors.border, 0)
				label(12, 40, 46, files, colors.text)
				label(77, 9, 235, "GAsset / Assets", colors.text)
				fill(77, 38, 234, 104, colors.surface, 4)
				for index, example := range examples {
					y := 38 + 26*float32(index)
					switch index {
					case 1:
						fill(77, y, 234, 26, colors.hover, 4)
					case 2:
						fill(77, y, 234, 26, colors.selected, 4)
						fill(79, y+4, 2, 18, colors.border, 0)
					case 3:
						fill(77, y+1, 234, 24, colors.focus, 4)
						fill(79, y+3, 230, 20, colors.surface, 2)
					}
					label(87, y+3, 130, example.name, colors.text)
					label(225, y+3, 84, example.state, colors.muted)
				}
				fill(77, 151, 69, 26, colors.action, 4)
				label(85, 154, 60, action, colors.actionText)
				fill(152, 151, 159, 26, colors.border, 4)
				fill(153, 152, 157, 24, colors.surface, 3)
				label(162, 154, 144, search, colors.muted)
				fill(77, 190, 36, 20, colors.action, 10)
				fill(95, 192, 16, 16, colors.actionText, 8)
				fill(125, 198, 183, 4, colors.track, 2)
				fill(125, 198, 110, 4, colors.action, 2)
			})
		})
}

func (d *Desktop) paletteEditorFooter(c *ui.Context) {
	draft := d.palettes.editor
	draft.updatePreview()
	busy := d.palettes.writeDone != nil
	valid := draft.invalidField < 0 && draft.validationErr == nil && draft.preview.Valid
	ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
	ui.Row(c.Key("theme-editor-footer")).FillWidth().Padding(4, 6).MinHeight(42).
		AlignItems(ui.Center).Gap(8).Children(func() {
		status := "settings.application_scope"
		if busy {
			status = "theme.saving"
		}
		ui.Text(c, appLabel(c, status)).Grow(1).MinWidth(0).
			FontSize(12 * settingsScale(c)).TextColor(c.Theme().TextMuted).Wrap()
		settingsButton(c.Key("theme-cancel"), appLabel(c, "cancel")).Disabled(busy).
			OnClick(func() { d.leavePaletteEditor(nil) })
		settingsPrimaryButton(c.Key("theme-save"), appLabel(c, "theme.save")).
			Disabled(busy || !valid || draft.revision != d.palettes.values.Revision).
			OnClick(d.finishPaletteEditor)
	})
}
