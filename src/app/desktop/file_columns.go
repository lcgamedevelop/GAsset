package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

const (
	fileColumnMinWidth = 60
	fileColumnMaxWidth = 900
	fileNameMinWidth   = 120
)

var defaultFileColumns = []ui.TableColumn{
	{ID: "name", Width: 340, Sortable: true},
	{ID: "type", Width: 88, Sortable: true},
	{ID: "size", Width: 92, Sortable: true},
	{ID: "modified", Width: 145, Sortable: true},
}

var optionalFileColumns = []ui.TableColumn{
	{ID: "created", Width: 145},
	{ID: "tags", Width: 120},
}

func (pane *browser) currentFileColumns() []ui.TableColumn {
	if pane.visibleColumns != nil {
		return pane.visibleColumns
	}
	return defaultFileColumns
}

func (d *Desktop) localizedFileColumns(c *ui.Context, pane *browser, width float32) []ui.TableColumn {
	alignment := ui.Start
	switch d.pluginUI.settings.values.FileTableAlignment {
	case preferences.FileTableCenter:
		alignment = ui.Center
	case preferences.FileTableEnd:
		alignment = ui.End
	}
	columns := slices.Clone(pane.currentFileColumns())
	var minimum float32
	for _, column := range columns {
		minimum += column.Width
	}
	scale := max(1, width/max(1, minimum))
	for i := range columns {
		columns[i].Title = filesLabel(c, "column."+columns[i].ID)
		columns[i].Align = alignment
		columns[i].Width *= scale
		columns[i].MinWidth = fileColumnMinWidth
		if columns[i].ID == "name" {
			columns[i].MinWidth = fileNameMinWidth
		}
		columns[i].MaxWidth = fileColumnMaxWidth
	}
	return columns
}

func fileTableSortHints(c *ui.Context, columns []ui.TableColumn, order *ui.SortOrder) func(ui.Element, int) {
	muted := paletteColors(c).muted
	return func(header ui.Element, index int) {
		column := columns[index]
		if !column.Sortable || column.ID == order.Column {
			return
		}
		color := muted.Alpha(0.4)
		if header.Hovered() {
			color = muted
		}
		ui.Box(c).Size(12, 12).Shrink(0).MarginStart(4).PassThrough().Draw(func(p *ui.Painter, r ui.Rect) {
			x, y := r.X+r.W/2, r.Y+r.H/2
			var hints ui.Path
			hints.MoveTo(x-2.5, y-1.5).LineTo(x, y-4).LineTo(x+2.5, y-1.5)
			hints.MoveTo(x-2.5, y+1.5).LineTo(x, y+4).LineTo(x+2.5, y+1.5)
			p.StrokePath(&hints, 1, color)
		})
	}
}

func drawFileTableSeparators(c *ui.Context, rows *[]ui.Element) {
	headerHeight := c.Theme().Space(8)
	color := paletteColors(c).divider
	// Use the laid-out cells from the virtual list so separators follow
	// scrolling and extend through the blank space after the last column.
	ui.Box(c).Key("file-row-separators").Absolute().Top(headerHeight).Bottom(0).Left(0).Right(0).
		PassThrough().Draw(func(p *ui.Painter, rect ui.Rect) {
		for _, row := range *rows {
			bounds := row.Bounds()
			y := bounds.Y + bounds.H - 1
			if bounds.H > 0 && y > rect.Y && y+1 <= rect.Y+rect.H {
				p.Fill(ui.Rect{X: rect.X, Y: y, W: rect.W, H: 1}, color, 0)
			}
		}
	})
}

type fileColumnsPopup struct {
	open bool
	x, y float32
}

func (d *Desktop) showFileColumns(c *ui.Context, popup *fileColumnsPopup, pane *browser) {
	// The anchor belongs to the pane, so hiding the column that opened the
	// chooser does not remove its menu or reset keyboard focus.
	anchor := ui.Box(c.Key("file-columns-anchor")).Absolute().Left(popup.x).Top(popup.y).Size(0, 0).PassThrough()
	menu := ui.ContextMenuBase(c, anchor, &popup.open)
	menu.Popup(func(panel ui.Element) {
		colors := paletteColors(c)
		rowHeight := max(18, c.Theme().FontSize+4)
		panel.Width(220).MaxHeight(420).Padding(6).Radius(5).Background(colors.raised).
			Border(1, colors.divider).Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.18))
		ui.Row(c).Height(24).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, filesLabel(c, "column")).TextColor(colors.muted)
		})
		for _, column := range slices.Concat(defaultFileColumns, optionalFileColumns) {
			current := pane.currentFileColumns()
			index := slices.IndexFunc(current, func(visible ui.TableColumn) bool { return visible.ID == column.ID })
			checked, disabled := index >= 0, column.ID == "name"
			label := filesLabel(c, "column."+column.ID)
			item := menu.CheckItem(checked).Key("file-column-" + column.ID).Label(label).
				Disabled(disabled).KeepOpen().FillWidth().Height(rowHeight).Gap(8).AlignItems(ui.Center).Radius(3)
			if item.Highlighted() {
				item.Background(colors.hover)
			}
			item.Children(func() {
				drawFileColumnCheck(c, colors, checked, disabled)
				text := ui.Text(c, label).SingleLine()
				if disabled {
					text.TextColor(colors.muted)
				}
			})
			if item.Clicked() {
				d.toggleFileColumn(pane, column, index)
			}
		}
		ui.Box(c).FillWidth().Height(1).Margin(3, 0).Background(colors.divider)
		label := filesLabel(c, "columns.reset")
		reset := menu.Item().Key("reset-file-columns").Label(label).FillWidth().
			Height(max(30, rowHeight)).Padding(0, 8).AlignItems(ui.Center).Radius(3)
		if reset.Highlighted() {
			reset.Background(colors.hover)
		}
		reset.Children(func() { ui.Text(c, label).SingleLine() })
		if reset.Clicked() {
			d.resetFileColumns(pane)
		}
	})
}

func drawFileColumnCheck(c *ui.Context, colors desktopPalette, checked, disabled bool) {
	box := ui.Box(c).Size(17, 17).Shrink(0).Radius(4)
	if !checked {
		box.Border(1, colors.border)
		return
	}
	fill := colors.action
	if disabled {
		fill = colors.muted
	}
	box.Background(fill).Draw(func(p *ui.Painter, r ui.Rect) {
		var check ui.Path
		check.MoveTo(r.X+4, r.Y+8.5).LineTo(r.X+7.5, r.Y+12).LineTo(r.X+13, r.Y+5.5)
		p.StrokePath(&check, 1.5, colors.actionText)
	})
}

func (d *Desktop) toggleFileColumn(pane *browser, column ui.TableColumn, index int) {
	d.focusFilePane(pane)
	current := slices.Clone(pane.currentFileColumns())
	if index < 0 {
		pane.visibleColumns = append(current, column)
		return
	}
	pane.visibleColumns = slices.Delete(current, index, index+1)
	pane.list.Columns.Order = deleteColumnOrder(pane.list.Columns.Order, column.ID)
	pane.tree.outline.List.Columns.Order = deleteColumnOrder(pane.tree.outline.List.Columns.Order, column.ID)
}

func (d *Desktop) resetFileColumns(pane *browser) {
	d.focusFilePane(pane)
	pane.visibleColumns = nil
	pane.list.Columns = ui.TableLayout{}
	pane.tree.outline.List.Columns = ui.TableLayout{}
}

func deleteColumnOrder(order []string, id string) []string {
	return slices.DeleteFunc(order, func(column string) bool { return column == id })
}
