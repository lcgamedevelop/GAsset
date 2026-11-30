package desktop

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

const (
	settingsContentInset  = 16
	settingsContentGutter = 10
	settingsFormInset     = 4
	settingsRowGap        = 8
	settingsActionInset   = 8
	settingsResetSize     = 26
)

type settingsActionColumn struct {
	width, iconWidth float32
	labels           []string
}

// settingsRecordLayout shares column widths across a list of comparable rows.
type settingsRecordLayout struct {
	statusWidth, statusHeight float32
	actionWidth, actionHeight float32
	actionInset               float32
	actions                   []float32
	compact, wrapActions      bool
}

func settingsContentWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	return max(1, width-settingsNavigationWidth(c)-2*settingsContentInset-settingsContentGutter)
}

func settingsTextWidth(c *ui.Context, labels ...string) float32 {
	var width float32
	for _, label := range labels {
		measured, _ := c.MeasureText(0, ui.Span{Text: label})
		width = max(width, measured)
	}
	return float32(math.Ceil(float64(width)))
}

func settingsActionWidth(c *ui.Context, labels ...string) float32 {
	return max(44, settingsTextWidth(c, labels...)+2*settingsActionInset)
}

func settingsButtonColumn(c *ui.Context, icon *ui.SVG, labels ...string) settingsActionColumn {
	column := settingsActionColumn{width: settingsActionWidth(c, labels...), labels: labels}
	if icon != nil {
		column.iconWidth = 22
		column.width += column.iconWidth
	}
	return column
}

func newSettingsRecordLayout(c *ui.Context, width float32, statuses []string, columns ...settingsActionColumn) settingsRecordLayout {
	font := c.Theme().FontSize
	statusWidth := settingsTextWidth(c, statuses...)
	actions := make([]float32, len(columns))
	gapWidth := float32(settingsRowGap * (len(columns) - 1))
	var preferredWidth float32
	for slot, column := range columns {
		actions[slot] = column.width
		preferredWidth += column.width
	}
	infoWidth := max(140, 7*font)
	statusSpace := statusWidth
	if statusWidth > 0 {
		statusSpace += settingsRowGap
	}
	layout := settingsRecordLayout{
		statusWidth:  statusWidth,
		actionHeight: max(32, font+12),
		actionInset:  settingsActionInset,
		actions:      actions,
		compact:      infoWidth+statusSpace+settingsRowGap+gapWidth+preferredWidth > width,
		wrapActions:  gapWidth+preferredWidth > width,
	}
	if limit := max(1, width-infoWidth-settingsRowGap); layout.compact && statusWidth > limit {
		layout.statusWidth = limit
		for _, label := range statuses {
			_, height := c.MeasureText(limit, ui.Span{Text: label})
			layout.statusHeight = max(layout.statusHeight, float32(math.Ceil(float64(height))))
		}
	}
	if layout.wrapActions {
		limitSettingsActionWidths(actions, width-gapWidth)
		layout.actionInset = 4
		for slot, column := range columns {
			textWidth := max(1, actions[slot]-2*layout.actionInset-column.iconWidth)
			for _, label := range column.labels {
				_, labelHeight := c.MeasureText(textWidth, ui.Span{Text: label})
				layout.actionHeight = max(layout.actionHeight, float32(math.Ceil(float64(labelHeight)))+8)
			}
		}
	}
	layout.actionWidth = gapWidth
	for _, action := range actions {
		layout.actionWidth += action
	}
	return layout
}

func limitSettingsActionWidths(widths []float32, available float32) {
	ordered := slices.Clone(widths)
	slices.Sort(ordered)
	var limit float32
	for index, width := range ordered {
		limit = float32(math.Floor(float64(available / float32(len(ordered)-index))))
		if width >= limit {
			break
		}
		available -= width
	}
	for slot, width := range widths {
		widths[slot] = min(width, limit)
	}
}

func (layout settingsRecordLayout) row(c *ui.Context, height float32, status string, information, actions func()) {
	row := ui.Row(c).FillWidth().MinWidth(0).MinHeight(height).AlignItems(ui.Center).Gap(settingsRowGap)
	if layout.compact {
		row.Wrap().Justify(ui.End).Padding(4, 0)
	}
	row.Children(func() {
		summary := ui.Row(c.Key("summary")).MinWidth(0).AlignItems(ui.Center).Gap(settingsRowGap)
		if layout.compact {
			summary.FillWidth().Shrink(0)
		} else {
			summary.Grow(1).Basis(0)
		}
		summary.Children(func() {
			ui.Column(c.Key("information")).Grow(1).MinWidth(0).Clip().Children(information)
			if layout.statusWidth > 0 {
				ui.Column(c.Key("status")).MinWidth(0).Width(layout.statusWidth).MinHeight(layout.statusHeight).
					Shrink(0).Clip().Justify(ui.Center).Children(func() {
					if status == "" {
						return
					}
					label := ui.Text(c, status).MinWidth(0).TextColor(paletteColors(c).muted).Tooltip(status)
					if layout.statusHeight == 0 {
						label.SingleLine()
					}
				})
			}
		})
		ui.Row(c.Key("actions")).Width(layout.actionWidth).Shrink(0).Gap(settingsRowGap).
			AlignItems(ui.Center).Children(actions)
	})
}

func (layout settingsRecordLayout) button(c *ui.Context, slot int, label string, drawIcon func(), disabled bool) ui.Element {
	colors := paletteColors(c)
	ink := colors.text
	button := shellRowBase(c, label, false).Width(layout.actions[slot]).MinWidth(0).Shrink(0).
		Height(layout.actionHeight).Padding(0, layout.actionInset).Clip().Justify(ui.Center).Disabled(disabled).Tooltip(label)
	if disabled {
		ink = colors.disabled
		button.Background(ui.Transparent)
	}
	return button.Children(func() {
		if drawIcon != nil {
			drawIcon()
		}
		text := ui.Text(c, label).MinWidth(0).Shrink(1).TextAlign(ui.Center).TextColor(ink).Role(ui.RoleNone).PassThrough()
		if layout.wrapActions {
			text.Wrap()
		} else {
			text.SingleLine()
		}
	})
}

func (layout settingsRecordLayout) empty(c *ui.Context, slot int) {
	ui.Box(c).Size(layout.actions[slot], layout.actionHeight).Shrink(0).PassThrough()
}

func settingsPropertyWidth(c *ui.Context) float32 {
	return max(220, settingsChoiceWidth(c)) + settingsResetSize + settingsRowGap
}

func (d *Desktop) settingsPropertyRow(c *ui.Context, page, key, title, hint string, controls func()) {
	row := settingsFieldRow(c, title, hint, settingsPropertyWidth(c), d.pluginUI.settings.focusedField == key, func() {
		d.settingsResetButton(c, title, page, key)
		controls()
	})
	d.revealSetting(key, row)
}

func (d *Desktop) revealSetting(key string, row ui.Element) {
	state := &d.pluginUI.settings
	if state.locatePending && state.focusedField == key {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
		state.locatePending = false
	}
}

func settingsFieldRow(c *ui.Context, title, hint string, controlWidth float32, highlighted bool, controls func()) ui.Element {
	scale := settingsScale(c)
	return ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		row := ui.Row(c.Key("field")).MinHeight(64+3*(scale-1)*13).Padding(14, settingsFormInset, 6, settingsFormInset)
		if highlighted {
			row.Background(paletteColors(c).selected)
		}
		settingsFormRow(c, row, settingsContentWidth(c)-2*settingsFormInset, controlWidth, func() {
			ui.Text(c, title).MinWidth(0).Wrap()
			if hint != "" {
				ui.Text(c, hint).MinWidth(0).FontSize(12 * scale).TextColor(paletteColors(c).muted).Wrap()
			}
		}, controls)
		settingsRowDivider(c.Key("separator"))
	})
}

func settingsRowDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(paletteColors(c).divider)
}

func settingsActionRow(c *ui.Context, actions func()) {
	ui.Row(c).FillWidth().MinWidth(0).MinHeight(44).AlignItems(ui.Center).Justify(ui.End).
		Wrap().Gap(settingsRowGap).Children(actions)
}

func settingsFormRow(c *ui.Context, row ui.Element, width, controlWidth float32, information, controls func()) {
	const gap = 12
	controlWidth = min(width, controlWidth)
	compact := width-controlWidth-gap < max(140, 7*c.Theme().FontSize)
	row.FillWidth().MinWidth(0).Gap(gap).AlignItems(ui.Center)
	if compact {
		row.Wrap().Justify(ui.End)
	}
	row.Children(func() {
		info := ui.Column(c.Key("description")).MinWidth(0).Gap(4).ClipX()
		if compact {
			info.FillWidth().Shrink(0)
		} else {
			info.Grow(1).Basis(0)
		}
		info.Children(information)
		ui.Row(c.Key("controls")).Width(controlWidth).MinWidth(0).Shrink(0).ClipX().Gap(settingsRowGap).
			AlignItems(ui.Center).Justify(ui.End).Children(controls)
	})
}

func settingsLine(c *ui.Context, label string) ui.Element {
	return ui.Text(c, label).MinWidth(0).SingleLine().Tooltip(label)
}

func settingsButton(c *ui.Context, label string) ui.Element {
	return ui.Button(c, label).MinWidth(0).Shrink(1).Clip().Tooltip(label).Justify(ui.Center).AlignItems(ui.Center)
}

func settingsPrimaryButton(c *ui.Context, label string) ui.Element {
	return ui.PrimaryButton(c, label).MinWidth(0).Shrink(1).Clip().Tooltip(label).Justify(ui.Center).AlignItems(ui.Center)
}

func settingsFlatButton(c *ui.Context, label string, drawIcon func()) ui.Element {
	return shellRowWithIcon(c, label, false, c.Theme().Text, drawIcon).MinWidth(0).Shrink(1).Clip().Tooltip(label).Justify(ui.Center)
}
