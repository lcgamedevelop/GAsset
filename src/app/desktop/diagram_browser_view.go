package desktop

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/diagramview"
)

func (d *Desktop) diagramBrowserPage(c *ui.Context, pane *browser) {
	session := d.paneSession(pane)
	if session == nil {
		ui.Text(c, directoryLabel(c, "loading")).TextColor(c.Theme().TextMuted)
		return
	}
	view := d.diagramBrowserFor(pane, session)
	location := view.location
	c.OnShortcut(0, ui.KeyEscape, func() {
		if diagramDirectoryCanBack(view, session.Workspace.Roots) {
			d.backDiagramFolder(pane, view)
		} else {
			d.showDocumentHistory(pane)
		}
	})
	ui.Column(c.Key("diagram-browser")).Fill().MinWidth(0).Gap(4).Children(func() {
		d.diagramBrowserToolbar(c, pane, view, session.Workspace.Roots)
		if location.problem != "" || len(location.items) == 0 {
			key := "empty"
			switch {
			case location.problem != "":
				key = "failed"
			case !location.loaded || view.loading || location.incomplete:
				key = "loading"
			case location.query != "":
				key = "no_matches"
			}
			ui.Row(c).Height(28).AlignItems(ui.Center).Children(func() {
				ui.Text(c, directoryLabel(c, key)).TextColor(c.Theme().TextMuted)
				if location.problem != "" {
					ui.Text(c, location.problem).SingleLine().MinWidth(0).Grow(1)
					diagramTextButton(c, "diagram-directory-retry", directoryLabel(c, "retry"), false).
						OnClick(func() { d.loadDiagramPage(pane, view, true, nil) })
				}
			})
		}
		if location.grid {
			d.diagramGrid(c, pane, view)
		} else {
			d.diagramTable(c, pane, view, session.Workspace.Roots)
		}
	})
}

func diagramDirectoryCanBack(view *diagramBrowser, roots []library.Root) bool {
	location := view.location
	if len(view.history) != 0 || location.query != "" || location.directory != "" {
		return true
	}
	mounted := 0
	for _, root := range roots {
		if root.Path != "" {
			mounted++
		}
	}
	return location.root != "" && mounted > 1
}

func (d *Desktop) diagramBrowserToolbar(c *ui.Context, pane *browser, view *diagramBrowser, roots []library.Root) {
	location := view.location
	ui.Row(c.Key("diagram-directory-toolbar")).FillWidth().Height(34).Gap(4).AlignItems(ui.Center).Children(func() {
		diagramTextButton(c, "diagram-directory-history", historyLabel(c, "recent"), false).
			OnClick(func() { d.showDocumentHistory(pane) })
		back := directoryLabel(c, "back")
		disabled := !diagramDirectoryCanBack(view, roots)
		d.diagramBrowserIcon(c, "diagram-directory-back", back, "back", disabled, false).
			OnClick(func() { d.backDiagramFolder(pane, view) })
		ui.ScrollHorizontal(c.Key("diagram-directory-path")).Role(ui.RoleNavigation).Grow(1).MinWidth(0).
			Height(28).Scrollbars(false).Children(func() {
			ui.Row(c).Height(28).Gap(4).AlignItems(ui.Center).Children(func() {
				crumb := func(name, root, directory string) {
					selected := root == location.root && directory == location.directory
					button := diagramTextButton(c, "diagram-path-"+root+":"+directory, name, false).
						Selected(selected).Tooltip(name).OnClick(func() { d.navigateDiagramFolder(pane, view, root, directory) })
					if selected && !button.Hovered() && !button.Pressed() {
						button.Background(paletteColors(c).selected)
					}
				}
				if len(roots) > 1 || location.root == "" {
					crumb(directoryLabel(c, "roots"), "", "")
				}
				for _, root := range roots {
					if root.ID == location.root {
						crumb(root.Label(), root.ID, "")
						break
					}
				}
				var directory string
				for part := range strings.SplitSeq(location.directory, "/") {
					if part == "" {
						continue
					}
					if directory != "" {
						directory += "/"
					}
					directory += part
					crumb(part, location.root, directory)
				}
			})
		})
		search := directoryLabel(c, "search")
		ui.SearchField(c.Key("diagram-directory-search"), &view.search).Label(search).Placeholder(search).
			Width(170).Height(28).MinWidth(72).Shrink(1).
			OnChange(func() { d.searchDiagramFolder(pane, view) })
		d.diagramBrowserIcon(c, "diagram-directory-details", directoryLabel(c, "list"), "list", false, !location.grid).
			OnClick(func() { location.grid = false })
		d.diagramBrowserIcon(c, "diagram-directory-thumbnails", directoryLabel(c, "grid"), "grid", false, location.grid).
			OnClick(func() { location.grid = true })
	})
}

func (d *Desktop) diagramBrowserIcon(c *ui.Context, key, label, icon string, disabled, selected bool) ui.Element {
	button := diagramToolbarButton(c, key, label, disabled).Size(28, 28).Selected(selected).Tooltip(label)
	if selected && !button.Hovered() && !button.Pressed() {
		button.Background(paletteColors(c).selected)
	}
	return button.Children(func() {
		d.applicationIcon(c, icon, 16).Disabled(disabled).PassThrough()
	})
}

func (d *Desktop) diagramTable(c *ui.Context, pane *browser, view *diagramBrowser, roots []library.Root) {
	location := view.location
	location.rows.Key = func(row int) any { return location.key(row) }
	location.rows.Label = func(row int) string { return diagramItemName(location, location.items[row]) }
	location.rows.Selected = &location.selected
	location.rows.RowHeight = max(float32(d.pluginUI.settings.fileSizes().row), c.Theme().FontSize+12)
	category := "type"
	if location.query != "" {
		category = "location"
	}
	columns := []ui.TableColumn{
		{ID: "name", Title: directoryLabel(c, "name"), Width: 330, MinWidth: 110},
		{ID: category, Title: directoryLabel(c, category), Width: 210, MinWidth: 110},
		{ID: "size", Title: directoryLabel(c, "size"), Width: 100, Align: ui.End},
		{ID: "modified", Title: directoryLabel(c, "modified"), Width: 150},
	}
	colors := paletteColors(c)
	theme := *c.Theme()
	const headerHeight = 38
	theme.Spacing = headerHeight / 8.0
	theme.Border, theme.Accent, theme.InactiveAccent, theme.AccentText = colors.divider, colors.selected, colors.selected, colors.text
	ui.Themed(c, &theme).FillWidth().Grow(1).MinHeight(0).Background(colors.surface).
		Border(1, colors.divider).Radius(theme.Radius).Clip().Draw(func(p *ui.Painter, rect ui.Rect) {
		rect.H = min(rect.H, headerHeight)
		p.Fill(rect, colors.hover, 0)
	}).Children(func() {
		var separators []ui.Element
		ui.Table(c.Key("diagram-directory-table"), &location.rows, columns, len(location.items), func(row, col int) {
			item := location.items[row]
			switch columns[col].ID {
			case "name":
				cell := ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().FillHeight().Children(func() {
					d.diagramItemIcon(c, pane, item, 16)
					ui.Text(c, diagramItemName(location, item)).SingleLine().MinWidth(0)
				})
				if row+1 < len(location.items) {
					separators = append(separators, cell)
				}
			case "type":
				text := featureLabel(c, pane.collectionProvider, pane.collectionLabel)
				if item.Entry.Directory {
					text = directoryLabel(c, "folder")
				}
				ui.Text(c, text).SingleLine()
			case "location":
				ui.Text(c, diagramItemLocation(item.Entry, roots)).SingleLine()
			case "size":
				text := "—"
				if location.query == "" && !item.Entry.Directory {
					text = entrySizeLabel(c, item.Entry)
				}
				ui.Text(c, text).SingleLine().FillWidth().TextAlign(ui.End)
			case "modified":
				text := "—"
				if location.query == "" && item.Entry.Modified != 0 {
					text = modified(item.Entry)
				}
				ui.Text(c, text).SingleLine()
			}
		}).Fill().OnSubmit(func() { d.submitDiagramItem(pane, view, location.selected, false) })
		drawFileTableSeparators(c, &separators)
	})
	if _, last := location.rows.Visible(); last+8 >= len(location.items) {
		d.loadDiagramPage(pane, view, false, nil)
	}
}

func (d *Desktop) diagramGrid(c *ui.Context, pane *browser, view *diagramBrowser) {
	location := view.location
	location.tiles.Key = func(index int) any { return location.key(index) }
	location.tiles.Label = func(index int) string { return diagramItemName(location, location.items[index]) }
	location.tiles.Selected = &location.selected
	width := float32(d.pluginUI.settings.fileSizes().tile)
	cover := float32(math.Round(float64(width) * 0.62))
	colors := paletteColors(c)
	ui.GridView(c.Key("diagram-directory-grid"), &location.tiles, len(location.items), width, cover+42, func(index int) {
		item := location.items[index]
		if index+8 >= len(location.items) {
			d.loadDiagramPage(pane, view, false, nil)
		}
		tile := ui.Column(c).Fill().Gap(2).Padding(5).Background(colors.surface).Clip()
		if index == location.selected {
			tile.Background(colors.selected)
			if pane.kind != "artboard" {
				tile.Border(1, colors.divider)
			}
		}
		tile.Children(func() {
			display := ui.Row(c).Height(cover).FillWidth().Center()
			visible := display.InView()
			display.Children(func() {
				thumbnail, coverWidth := assetInspection{}, cover
				if visible && pane.kind == "artboard" {
					style := thumbnails.CoverStyle{Palette: d.palette(c.Theme().Dark), Background: previewColor(colors.surface)}
					thumbnail, coverWidth = d.inspectAssetThumbnail(pane, item.Entry, style), width-10
				} else if visible {
					thumbnail = d.inspectDiagramThumbnail(pane, item)
				}
				if thumbnail.bitmap != nil {
					ui.Image(c.Key("diagram-cover"), thumbnail.bitmap).Fit(ui.Contain).Size(coverWidth, cover)
					return
				}
				d.diagramItemIcon(c, pane, item, cover*0.49)
			})
			ui.Text(c, diagramItemName(location, item)).FillWidth().SingleLine().TextAlign(ui.Center)
		})
	}).Grow(1).Padding(4, 8).OnSubmit(func() { d.submitDiagramItem(pane, view, location.selected, false) })
}

func (d *Desktop) diagramItemIcon(c *ui.Context, pane *browser, item diagramview.CollectionItem, size float32) {
	if item.Entry.Directory {
		d.applicationIcon(c, "folder", size).PassThrough()
		return
	}
	d.drawDocumentIcon(c, pane.kind, size, false)
}

func diagramItemLocation(entry library.Entry, roots []library.Root) string {
	if len(roots) > 1 {
		for _, root := range roots {
			if root.ID == entry.RootID {
				return root.Label() + "/" + entry.Relative
			}
		}
	}
	return entry.Relative
}
