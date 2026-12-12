package desktop

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func (d *Desktop) content(c *ui.Context, width, height float32) {
	if d.git.show {
		d.gitPage(c, width, height)
		return
	}
	if pane := d.browser(); pane != nil && directoryBrowserKind(pane.kind) {
		if view := d.preview.markdown; view != nil && view.pane == pane && view.chooser {
			d.markdownChooser(c, view)
		} else if pane.browsingDocuments {
			d.diagramBrowserPage(c, pane)
		} else {
			d.documentHistoryPage(c, pane)
		}
		return
	}
	defer d.quickLook(c)
	group := d.filePanes[d.settings.Active]
	if group == nil {
		empty := ui.Column(c.Key("no-workspaces")).Fill().Center().Gap(12).Padding(24)
		if dropped := empty.DroppedFiles(); len(dropped) != 0 {
			d.beginAdd()
			d.addFolders(dropped)
		}
		empty.Children(func() {
			ui.Text(c, appLabel(c, "workspace.empty.title")).FontSize(23).Bold()
			ui.Text(c, appLabel(c, "workspace.empty.help")).TextColor(c.Theme().TextMuted)
			ui.PrimaryButton(c, appLabel(c, "workspace.add")).OnClick(d.beginAdd)
		})
		return
	}
	x, y := workspaceInsets(width, height)
	ui.Column(c.Key("file-workspace")).Fill().MinWidth(0).MinHeight(0).Padding(y, x).Children(func() {
		d.renderFilePanes(c.Key(d.settings.Active), group, group.layout.root, width-2*x, height-2*y)
	})
}

func (d *Desktop) filePane(c *ui.Context, pane *browser, width, height float32) {
	if view := d.preview.markdown; view != nil && view.pane == pane && view.chooser {
		d.markdownChooser(c, view)
		return
	}
	gap := float32(4)
	headerHeight := workspaceTableHeaderHeight(c, height)
	if height < workspaceCompactHeight {
		gap = 0
	}
	pane.fileKeys.results = nil
	ui.Column(c).Bind(&pane.focusScope).Fill().MinWidth(0).MinHeight(0).Gap(gap).Children(func() {
		d.toolbar(c, pane, width)
		d.pathSuggestions(c, pane)
		if len(pane.fileFilter.selected) > 0 {
			d.activeFileFilters(c, pane)
		}
		d.pathError(c, pane, width)
		pane.dropActive, pane.dropDestination = false, ""
		results := func(width float32) {
			if pane.place.Mode != "Grid" && pane.place.Mode != fileColumnsMode {
				message := ""
				if len(pane.rows) == 0 {
					message = d.fileResultsMessage(c, pane)
				}
				d.fileTableSurface(c, pane, width, headerHeight, message)
			} else {
				workspaceFrame(c, ui.Column(c)).Fill().Children(func() { d.results(c, pane, width-2) })
			}
		}
		showInfo := d.inspector && d.browser() == pane
		switch {
		case showInfo && width >= fileInfoMinimumWidth:
			pane.inspectorInPlace = false
			d.fileInfoSplit(c, pane, width, results)
		case showInfo && pane.inspectorInPlace:
			ui.Column(c.Key("narrow-file-info")).FillWidth().Grow(1).MinHeight(0).
				Children(func() { d.inspect(c, pane) })
		default:
			ui.Row(c).Grow(1).FillWidth().MinHeight(0).AlignItems(ui.Stretch).Children(func() { results(width) })
		}
		d.filePaneFooter(c, pane, width)
	})
}

func (d *Desktop) toolbar(c *ui.Context, pane *browser, width float32) {
	workspace, _ := d.workspaceByID(pane.workspaceID)
	options := explorerToolbarOptions{
		Icons: d.customIcons(),
		Path: func(c *ui.Context, layout explorerToolbarLayout) {
			d.toolbarPath(c, pane, layout, width)
		},
		Search:        &pane.search,
		SearchChanged: func() { d.setFileSearch(pane, pane.search) },
		SearchExit: func() {
			if pane.fileKeys.results != nil {
				pane.fileKeys.results.Focus(c)
			}
		},
		SearchShortcut: d.fileToolbarShortcutActive(c, pane),
		Layout:         pane.place.Mode,
		SetLayout:      func(mode string) { d.setFilePaneLayout(pane, mode) },
		FilterActive:   len(pane.fileFilter.selected) > 0,
		Filter:         func(c *ui.Context) { d.filter(c, pane) },
		FilterOpened: func() {
			pane.fileFilter.resetGroupExpansion()
			pane.fileFilter.queryInput.Focus(c)
		},
		WorkspaceName: workspace.Name,
		PaneMenu:      func(menu *ui.Menu) { d.filePaneMenu(c, menu, pane, workspace) },
	}
	options.Back, options.Forward, options.Up = d.filePaneNavigation(pane)
	explorerToolbar(c, &pane.toolbarState, width, options)
}

func (d *Desktop) filePaneNavigation(pane *browser) (back, forward, up func()) {
	if pane.historyPos > 0 {
		back = func() { d.goHistory(pane, -1) }
	}
	if pane.historyPos+1 < len(pane.history) {
		forward = func() { d.goHistory(pane, 1) }
	}
	if pane.place.Directory != "." && pane.kind == "" && !pane.allRoots {
		up = func() { d.navigate(pane, pane.place.RootID, path.Dir(pane.place.Directory)) }
	}
	return back, forward, up
}

func (d *Desktop) setFilePaneLayout(pane *browser, mode string) {
	if mode == pane.place.Mode {
		return
	}
	pane.columns = fileColumnView{}
	pane.clearFileSelection()
	pane.place.Mode = mode
	if pane.browsesColumns() {
		pane.columns.follow(pane.place)
	}
	d.save(pane)
}

func (d *Desktop) filePaneMenu(c *ui.Context, menu *ui.Menu, pane *browser, workspace library.Workspace) {
	if pane.pendingWorkspace != "" {
		menu.Item(appLabel(c, "pane.loading")).ID("loading").Disabled(true)
	}
	menu.Submenu(appLabel(c, "pane.switch_workspace"), func(menu *ui.Menu) {
		for _, workspace := range d.settings.Workspaces {
			if menu.Item(workspace.Name).ID(workspace.ID).Checked(workspace.ID == pane.workspaceID).
				Disabled(pane.pendingWorkspace != "").Chosen() {
				d.window.Update(func() { d.switchPaneWorkspace(pane, workspace.ID) })
			}
		}
	})
	menu.Separator()
	if len(workspace.Roots) > 1 {
		menu.Submenu(filesLabel(c, "toolbar.mounts"), func(menu *ui.Menu) { d.pathMounts(menu, pane) })
	}
	group := d.filePanes[d.settings.Active]
	if group != nil {
		canSplit := len(group.browsers) < paneLimit && pane.pendingWorkspace == ""
		if menu.Item(appLabel(c, "pane.split.right")).ID("split-right").Disabled(!canSplit).Chosen() {
			d.window.Update(func() { d.splitFilePane(pane, paneSplitRight) })
		}
		if menu.Item(appLabel(c, "pane.split.down")).ID("split-down").Disabled(!canSplit).Chosen() {
			d.window.Update(func() { d.splitFilePane(pane, paneSplitDown) })
		}
		if len(group.browsers) > 1 {
			if menu.Item(appLabel(c, "pane.single")).ID("keep-only").Disabled(pane.pendingWorkspace != "").Chosen() {
				d.window.Update(func() { d.keepOnlyFilePane(pane) })
			}
			if menu.Item(appLabel(c, "pane.close")).ID("close").Disabled(pane.pendingWorkspace != "").Chosen() {
				d.window.Update(func() { d.closeFilePane(pane) })
			}
		}
		menu.Separator()
	}
	if shortcutMenuItem(c, menu.Item(appLabel(c, "tasks.open")).ID("tasks"), "tasks").Chosen() {
		d.tasks.show = !d.tasks.show
	}
}

func (d *Desktop) filePaneFooter(c *ui.Context, pane *browser, width float32) {
	colors := paletteColors(c)
	ui.Row(c.Key("explorer-footer")).FillWidth().Height(30).Padding(0, 4).Gap(8).Shrink(0).
		AlignItems(ui.Center).
		Children(func() {
			entry, selected := selectedEntry(pane)
			if pane.dropActive {
				ui.Text(c, d.fileDropDescription(c, pane)).SingleLine().Grow(1).MinWidth(0).FontSize(12).TextColor(colors.text)
			} else {
				color := colors.muted
				var caption string
				if count := pane.fileKeys.selection.Len(); count > 1 {
					caption = fmt.Sprintf(appLabel(c, "shortcut.selected_count"), count)
					color = colors.text
				} else if selected {
					caption = fmt.Sprintf("%s · %s · %s", entry.Name, fileFooterType(c, entry), entrySizeLabel(c, entry))
					color = colors.text
				} else {
					totals := pane.browseTotals
					caption = fmt.Sprintf("%s %s / %s %s · %s", d.formatCount(c, uint64(totals.Files)),
						filesLabel(c, "count.files"), d.formatCount(c, uint64(totals.Folders)),
						filesLabel(c, "count.folders"), byteSize(totals.Bytes))
				}
				if workspace, ok := d.workspaceByID(pane.workspaceID); ok && width < 460 {
					caption = workspace.Name + " · " + caption
				}
				ui.Text(c, caption).SingleLine().Grow(1).MinWidth(0).FontSize(12).TextColor(color)
				if !selected && width >= 400 && (strings.TrimSpace(pane.search) != "" || len(pane.fileFilter.selected) > 0) {
					ui.Textf(c, "%s %s", filesLabel(c, "count.visible"), d.formatCount(c, uint64(len(pane.rows)))).
						SingleLine().Shrink(0).FontSize(12).TextColor(colors.muted)
				}
			}
			minWidth := float32(415)
			if session := d.paneSession(pane); session != nil && session.Status().Running &&
				(!pane.watchesTree() || !pane.hasTreeSnapshot()) {
				minWidth = 550
				if width >= 244 {
					ui.Text(c, filesLabel(c, "task.kind.resource.scan")).FontSize(12).TextColor(colors.muted).Shrink(0)
				}
			}
			label := appLabel(c, "tasks.open")
			shortcutTooltip(c, ui.Button(c.Key("file-task-center"), label), label, "tasks").Height(24).Padding(0, 8).Shrink(0).
				OnClick(func() { d.tasks.show = true })
			if width < minWidth {
				return
			}
			ui.Row(c.Key("view-size")).Width(226).FillHeight().Shrink(0).Padding(0, 6).Gap(8).
				AlignItems(ui.Center).BorderWidth(0, 0, 0, 1).BorderColor(colors.divider).Children(func() {
				ui.Text(c, filesLabel(c, "size")).FontSize(12).TextColor(colors.muted)
				slider, size := d.fileSizeSlider(c.Key("view-size-slider"), pane.place.Mode == "Grid", filesLabel(c, "size"))
				slider.Grow(1)
				ui.Textf(c, "%dpx", size).Width(36).FontSize(12).TextColor(colors.muted)
			})
		})
}

func fileFooterType(c *ui.Context, entry library.Entry) string {
	if entry.Directory {
		return filesLabel(c, "folder")
	}
	dot := strings.LastIndexByte(entry.Name, '.')
	if dot <= 0 || dot == len(entry.Name)-1 {
		return "FILE"
	}
	return entry.Name[dot+1:]
}

func (d *Desktop) fileResultsMessage(c *ui.Context, pane *browser) string {
	if session := d.paneSession(pane); session == nil || session.Status().Running {
		return filesLabel(c, "files.loading")
	}
	if pane.search != "" || len(pane.fileFilter.selected) > 0 || pane.kind != "" {
		return filesLabel(c, "files.empty")
	}
	return filesLabel(c, "folder.empty")
}

func (d *Desktop) results(c *ui.Context, pane *browser, width float32) {
	pane.prepareFileSelection()
	if pane.place.Mode == fileColumnsMode {
		d.fileColumnResults(c, pane, width)
		return
	}
	submit := func() {
		d.focusFilePane(pane)
		if entry, ok := shortcutSelectedEntry(pane); ok {
			d.submitFileEntry(pane, entry)
		}
	}
	key := func(index int) any { return pane.rows[index].ID }
	label := func(index int) string { return pane.rows[index].Name }
	if len(pane.rows) == 0 && pane.place.Mode == "Grid" {
		surface := ui.Column(c).Grow(1).Center().Padding(20)
		d.folderContextMenu(c, surface, pane)
		surface.Bind(&pane.emptyFiles).Focusable().OnClick(func() {
			d.focusFilePane(pane)
			pane.emptyFiles.Focus(c)
		})
		d.bindFileResultsKeys(c, surface, pane, &fileResultsKeys{handle: &pane.emptyFiles})
		d.fileDrop(c, surface, pane, library.Entry{})
		surface.Children(func() {
			ui.Text(c, d.fileResultsMessage(c, pane)).TextColor(c.Theme().TextMuted)
		})
		return
	}
	if pane.place.Mode == "Tree" {
		d.outlineView(c, pane, width)
		return
	}
	if pane.place.Mode == "Grid" {
		pane.grid.Key, pane.grid.Label, pane.grid.Selected = key, label, &pane.selected
		pane.grid.Selection = &pane.fileKeys.selection
		tile := float32(d.pluginUI.settings.fileSizes().tile)
		cover := float32(math.Round(float64(tile) * 0.62))
		colors := paletteColors(c)
		tileHeight := cover + 54
		keys := fileResultsKeys{handle: &pane.grid.Handle, width: width, tile: tile, height: tileHeight}
		grid := ui.GridView(c.Key("grid"), &pane.grid, len(pane.rows), tile, tileHeight, func(index int) {
			d.dispatchFileResultsKeys(c, pane, &keys)
			entry := d.entryAt(pane, index)
			selectTile := func(mods ui.Modifiers) {
				pane.selectFileRow(index, mods)
				pane.selected = index
				d.focusFilePane(pane)
				pane.grid.Handle.Focus(c)
			}
			target := ui.Column(c).Fill().Gap(2).Padding(5).Background(colors.surface).Clip().ContextMenu(func(menu *ui.Menu) {
				pane.chooseFileMenuRow(index)
				pane.selected = index
				d.focusFilePane(pane)
				d.entryMenu(c, menu, pane, entry)
			})
			chosen := pane.fileKeys.selection.Has(pane.rows[index].ID)
			if chosen {
				target.Background(colors.selected).Border(1, colors.divider)
			}
			// The draggable tile receives pointer clicks before the grid cell.
			target.OnClick(func() { selectTile(target.ClickModifiers()) })
			if target.DoubleClicked() {
				selectTile(0)
				submit()
			}
			d.draggableFile(target, pane, entry)
			d.fileInfoHover(c, target, entry)
			if pane.rows[index].Directory {
				entry.ID = pane.rows[index].ID
				d.fileDrop(c, target, pane, entry)
			}
			target.Children(func() {
				display := ui.Column(c).Height(cover).FillWidth().Center()
				if entry.Directory {
					display.Background(colors.raised)
				}
				visible := display.InView()
				var preview assetInspection
				if visible {
					preview, _ = d.localThumbnail(pane, entry, false)
				}
				display.Children(func() {
					d.thumbnailBody(c, preview, entry.Name, func() {
						iconSize := cover * 0.62
						if entry.Directory {
							iconSize = cover * 0.49
						}
						d.drawAssetIcon(c, entry, iconSize)
					}, cover)
				})
				ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).Children(func() {
					name := ui.Text(c, entry.Name).SingleLine().TextAlign(ui.Center).Grow(1).MinWidth(0)
					if entry.Ignored {
						name.TextColor(colors.muted)
					}
					d.fileDetailsAction(c, pane, entry, chosen && pane.selected == index)
				})
				caption := thumbnailStatus(c, preview)
				if caption == "" && pane.search != "" {
					caption = entry.Relative
				}
				if caption != "" {
					ui.Text(c, caption).SingleLine().TextAlign(ui.Center).TextColor(colors.muted).FontSize(11).FillWidth()
				}
			})
		}).Grow(1).Padding(4, 8).OnSubmit(submit).OnChange(func() { d.focusFilePane(pane) })
		d.fileResultContextMenu(c, grid, pane)
		d.fileDrop(c, grid, pane, library.Entry{})
		d.bindFileResultsKeys(c, grid, pane, &keys)
		return
	}
	pane.list.Key, pane.list.Label, pane.list.Selected = key, label, &pane.selected
	pane.list.Selection = &pane.fileKeys.selection
	pane.list.RowHeight = max(float32(d.pluginUI.settings.fileSizes().row), c.Theme().FontSize+12)
	pane.list.Sort = &pane.order
	pane.list.DragRows = func(rows []int) any {
		if len(rows) != 1 || rows[0] >= len(pane.rows) {
			return nil
		}
		return d.fileDragValue(pane, d.entryAt(pane, rows[0]))
	}
	pane.list.CellMenu = func(menu *ui.Menu, row, _ int) {
		if row >= 0 && row < len(pane.rows) {
			pane.chooseFileMenuRow(row)
			pane.selected = row
			d.focusFilePane(pane)
			d.entryMenu(c, menu, pane, d.entryAt(pane, row))
		}
	}
	columns := d.localizedFileColumns(c, pane, width)
	pane.list.HeaderCell = fileTableSortHints(c, columns, &pane.order)
	var separators []ui.Element
	keys := fileResultsKeys{handle: &pane.list.Handle, list: &pane.list}
	table := ui.Table(c.Key("details"), &pane.list, columns, len(pane.rows), func(row, col int) {
		d.dispatchFileResultsKeys(c, pane, &keys)
		cell := d.fileTableCell(c, pane, d.entryAt(pane, row), columns[col], nil,
			pane.selected == row && pane.fileKeys.selection.Has(pane.rows[row].ID))
		if col == 0 && row+1 < len(pane.rows) {
			separators = append(separators, cell)
		}
	}).Grow(1).OnSubmit(submit).OnChange(func() {
		d.focusFilePane(pane)
		d.sortTable(pane)
	})
	d.folderContextMenu(c, table, pane)
	drawFileTableSeparators(c, &separators)
	d.fileDrop(c, table, pane, library.Entry{})
	d.bindFileResultsKeys(c, table, pane, &keys)
}

func (d *Desktop) fileTableSurface(c *ui.Context, pane *browser, width, headerHeight float32, message string) {
	surface := workspaceTableFrame(c, headerHeight).Grow(1).FillHeight()
	popup := ui.Local(surface, "file-columns-popup", func() fileColumnsPopup { return fileColumnsPopup{} })
	headerMenu := func(_ *ui.Menu, _ int) {
		x, y, over := surface.PointerPosition()
		if !over || y > headerHeight+1 {
			x, y = 0, headerHeight
		}
		*popup = fileColumnsPopup{open: true, x: x, y: y}
	}
	pane.list.HeaderMenu = headerMenu
	pane.tree.outline.List.HeaderMenu = headerMenu
	surface.Children(func() {
		d.results(c, pane, width-2)
		d.showFileColumns(c, popup, pane)
		if message != "" {
			ui.Column(c).Absolute().Top(headerHeight).Bottom(0).Left(0).Right(0).Center().PassThrough().
				Children(func() { ui.Text(c, message).TextColor(c.Theme().TextMuted).PassThrough() })
		}
	})
}

const (
	fileTableIconSize = 16
	fileTableCellGap  = 8
)

func (d *Desktop) fileTableCell(c *ui.Context, pane *browser, item library.Entry, column ui.TableColumn, folderArtwork *ui.SVG, selected bool) ui.Element {
	cell := ui.Row(c).Grow(1).FillHeight().MinWidth(0).AlignItems(ui.Center).Justify(column.Align).
		Gap(fileTableCellGap).LineHeight(1.3)
	if item.Directory {
		d.fileDrop(c, cell, pane, item)
	}
	cell.Children(func() {
		switch column.ID {
		case "name":
			ui.Row(c.Key("file-name-content")).Grow(1).MinWidth(0).Clip().Gap(fileTableCellGap).
				AlignItems(ui.Center).Justify(column.Align).Children(func() {
				if folderArtwork == nil {
					d.drawAssetIcon(c, item, fileTableIconSize)
				} else {
					drawApplicationIcon(c, d.customIcons(), "folder", folderArtwork, fileTableIconSize)
				}
				name := ui.Text(c, item.Name).NoWrap().MaxLines(1).MinWidth(0)
				if item.Ignored {
					name.TextColor(c.Theme().TextMuted)
				}
			})
			if !d.pluginUI.settings.values.FileInfoOnHover {
				ui.Row(c.Key("file-details-slot")).Width(fileDetailsButtonSize).Shrink(0).AlignItems(ui.Center).Children(func() {
					d.fileDetailsAction(c, pane, item, selected)
				})
			}
		case "type":
			ui.Text(c, fileTypeLabel(c, item)).SingleLine().MinWidth(0)
		case "size":
			if item.RootID != "" {
				if folderSizePending(item) {
					ui.Spinner(c).Size(14, 14).Label(entrySizeLabel(c, item))
				} else {
					ui.Text(c, entrySizeLabel(c, item)).SingleLine().MinWidth(0).FontFeatures("tnum")
				}
			}
		case "modified":
			if item.RootID != "" {
				ui.Text(c, modified(item)).SingleLine().MinWidth(0).FontFeatures("tnum")
			}
		case "created":
			ui.Text(c, "—").SingleLine()
		}
	})
	d.fileInfoHover(c, cell, item)
	return cell
}

func (d *Desktop) sortTable(pane *browser) {
	spec := d.settings.Sort
	spec.Field, spec.Descending = library.SortField(pane.order.Column), pane.order.Descending
	if spec != d.settings.Sort {
		d.setSort(spec)
	}
}

func (d *Desktop) entryMenu(c *ui.Context, menu *ui.Menu, pane *browser, entry library.Entry) {
	command := func(label, id string) {
		run := d.fileCommand(c, pane, id, entry)
		if shortcutMenuItem(c, menu.Item(filesLabel(c, label)).ID(id).Disabled(run == nil), id).Chosen() && run != nil {
			d.focusFilePane(pane)
			run()
		}
	}
	if entry.RootID != "" {
		openLabel := "file.open"
		if entry.Directory {
			openLabel = "file.enter"
		}
		command(openLabel, "open")
		if pane.fileKeys.selection.Len() <= 1 {
			d.markdownDiagramActions(c, menu, pane, entry)
		}
		if d.canPreview(entry) {
			command("preview.quick", "preview")
		}
		command("file.rename", "rename")
		command("file.copy", "copy")
		command("file.cut", "cut")
		command("file.delete", "delete")
		if pane.fileKeys.selection.Len() > 1 {
			command("file.copy.path", "copy_path")
			return
		}
		if menu.Item(filesLabel(c, "file.reveal")).ID("reveal").Chosen() {
			d.reveal(pane, entry)
		}
		command("file.copy.path", "copy_path")
		if entry.Directory && menu.Item(filesLabel(c, "size.calculate")).ID("calculate-size").Disabled(entry.ID < 0).Chosen() {
			d.calculateFolder(pane, entry)
		}
		if entry.Directory {
			d.gitDirectoryAction(c, menu, pane, entry.RootID, entry.Relative)
		}
		if entry.ID > 0 && d.otherFilePane(pane) != nil {
			if menu.Item(filesLabel(c, "file.copy_to_pane")).ID("copy-to-pane").Chosen() {
				d.beginFileAction(pane, library.Copy, entry)
			}
			if menu.Item(filesLabel(c, "file.move_to_pane")).ID("move-to-pane").Chosen() {
				d.beginFileAction(pane, library.Move, entry)
			}
		}
		menu.Submenu(filesLabel(c, "ignore.menu"), func(menu *ui.Menu) {
			if menu.Item(filesLabel(c, "file.hide_path")).ID("ignore-path").Checked(entry.Ignored).Chosen() {
				d.toggleIgnoredPath(pane, entry)
			}
			if menu.Item(filesLabel(c, "ignore.manage")).ID("manage-entry-ignores").Chosen() {
				d.openIgnoreSettings(pane)
			}
		})
		return
	}
	command("file.create", "new_folder")
	command("refresh", "refresh")
	d.gitDirectoryAction(c, menu, pane, pane.place.RootID, pane.place.Directory)
	menu.Submenu(filesLabel(c, "sort"), func(menu *ui.Menu) { d.sortMenu(c, menu) })
}

func (d *Desktop) reveal(pane *browser, entry library.Entry) {
	d.withSource(pane, entry, "", func(path string) error {
		if entry.Symlink {
			return mygo.Shell.OpenPath(filepath.Dir(path))
		}
		mygo.Shell.ShowItemInFolder(path)
		return nil
	})
}

func (d *Desktop) copyPath(pane *browser, entry library.Entry) {
	d.withSource(pane, entry, "gasset.explorer.file.path_copied", func(path string) error {
		mygo.Clipboard.WriteText(path)
		return nil
	})
}

func (d *Desktop) withSource(pane *browser, entry library.Entry, status string, action func(string) error) {
	root, ok := d.paneRoot(pane, entry.RootID)
	if !ok {
		return
	}
	go func() {
		var path string
		var err error
		if entry.Symlink {
			path, err = root.ResolveBrowseLink(entry, false)
		} else {
			path, err = sourcePath(root, entry)
		}
		if err == nil {
			err = action(path)
		}
		d.window.Update(func() {
			if d.closing {
				return
			}
			if err != nil {
				d.report(err)
			} else {
				d.status = status
			}
		})
	}()
}

func (d *Desktop) navigate(pane *browser, rootID, relative string) {
	d.navigatePath(pane, pathRequest{rootID: rootID, input: path.Clean(relative), historyIndex: -1})
}

func (d *Desktop) goHistory(pane *browser, step int) {
	if d.paneSession(pane) == nil {
		return
	}
	position := pane.historyPos + step
	if position < 0 || position >= len(pane.history) {
		return
	}
	place := pane.history[position]
	d.navigatePath(pane, pathRequest{rootID: place.RootID, input: place.Directory, historyIndex: position})
}

func (d *Desktop) setPlace(pane *browser, place library.ViewState, selection fileColumnSelection) {
	if pane.browsesColumns() && pane.entries != nil {
		pane.columns.follow(pane.place)
		column := pane.columns.active()
		column.rows, column.entries = pane.rows, pane.entries
		column.metadata.reset(pane.metadata.cached)
		column.loaded = !pane.filesDirty
		column.branch, column.err = "", nil
	}
	pane.place, pane.kind, pane.search, pane.allRoots = place, "", "", false
	pane.clearFileSelection()
	if pane.browsesColumns() {
		pane.columns.follow(place)
	}
	pane.columns.selection, pane.columns.loadErr = selection, nil
	pane.selected = -1
	pane.entries = nil
	pane.rows = nil
	pane.browseTotals = library.BrowseTotals{}
	d.save(pane)
	d.loadFilePane(pane, false)
}

func (d *Desktop) save(pane *browser) {
	if !d.isCurrentPane(pane) {
		return
	}
	d.savePaneLayout(d.settings.Active, d.filePanes[d.settings.Active])
}
