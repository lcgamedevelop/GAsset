package desktop

import (
	"context"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const fileColumnsMode = "Columns"

type fileColumnSelection struct {
	id     int64
	submit bool
}

type fileColumnView struct {
	rootID    string
	trail     []*fileColumn
	results   fileColumn
	scroll    ui.ScrollState
	showTrail bool
	selection fileColumnSelection
	loadErr   error
}

type fileColumn struct {
	directory         string
	list              ui.ListState
	rows              []library.Reference
	entries           map[int64]library.Entry
	metadata          fileMetadataPages
	loaded            bool
	err               error
	branch            string
	selected          int
	pointerNavigation bool
}

func (pane *browser) browsesColumns() bool {
	return pane.place.Mode == fileColumnsMode && pane.place.RootID != "" &&
		pane.kind == "" && !pane.allRoots && strings.TrimSpace(pane.search) == ""
}

func (view *fileColumnView) follow(place library.ViewState) {
	directory := path.Clean(place.Directory)
	if len(view.trail) == 0 || view.rootID != place.RootID {
		view.rootID = place.RootID
		view.trail = []*fileColumn{{directory: directory}}
		view.scroll.X = 0
		return
	}
	if view.active().directory == directory {
		return
	}
	anchor := view.trail[0].directory
	if directory != anchor && anchor != "." && !strings.HasPrefix(directory, anchor+"/") {
		view.trail = []*fileColumn{{directory: directory}}
		view.scroll.X = 0
		return
	}
	route := []string{directory}
	for current := directory; current != anchor; {
		current = path.Dir(current)
		route = append(route, current)
	}
	slices.Reverse(route)
	common := 0
	for common < min(len(route), len(view.trail)) && route[common] == view.trail[common].directory {
		common++
	}
	clear(view.trail[common:])
	view.trail = view.trail[:common]
	for _, folder := range route[common:] {
		view.trail = append(view.trail, &fileColumn{directory: folder})
	}
	if common < len(route) {
		view.scroll.X = math.MaxFloat32
	}
}

func (view *fileColumnView) active() *fileColumn {
	return view.trail[len(view.trail)-1]
}

func (view *fileColumnView) parents() []*fileColumn {
	return view.trail[:max(0, len(view.trail)-1)]
}

func (column *fileColumn) selectBranch(directory string) {
	branch := path.Base(directory)
	if column.branch == branch {
		return
	}
	column.branch = branch
	column.list.Choose(slices.IndexFunc(column.rows, func(row library.Reference) bool {
		return row.Directory && row.Name == branch
	}))
}

func (d *Desktop) loadColumnParents(ctx context.Context, session *library.Session, pane *browser,
	revision uint64, query library.Query, columns []*fileColumn) {
	for _, column := range columns {
		if ctx.Err() != nil {
			return
		}
		query.Directory = column.directory
		rows, metadata, _, err := session.BrowseReferences(ctx, query, metadataPage)
		entries := make(map[int64]library.Entry, len(metadata))
		for _, entry := range metadata {
			entries[entry.ID] = entry
		}
		d.window.Update(func() {
			if d.closing || pane.revision != revision || d.paneSession(pane) != session ||
				!slices.Contains(pane.columns.parents(), column) {
				return
			}
			column.err, column.loaded = err, err == nil
			if err == nil {
				column.rows, column.entries = rows, entries
				column.metadata.reset([]int{0})
				column.branch = ""
			}
		})
	}
}

func (d *Desktop) fileColumnResults(c *ui.Context, pane *browser, width float32) {
	view := &pane.columns
	browse := pane.browsesColumns()
	if view.showTrail != browse {
		view.showTrail = browse
		view.scroll.X = 0
		if browse && len(view.trail) > 1 {
			view.scroll.X = math.MaxFloat32
		}
	}
	visible := []*fileColumn{&view.results}
	rootID := ""
	if browse {
		view.follow(pane.place)
		visible, rootID = view.trail, view.rootID
	}
	scroll := ui.ScrollHorizontal(c.Key("file-column-scroll")).Fill().MinWidth(0).MinHeight(0).
		AlignItems(ui.Stretch).TrackScroll(&view.scroll).Label(filesLabel(c, "layout.columns"))
	scroll.Children(func() {
		for index, column := range visible {
			active := index == len(visible)-1
			child := ""
			if !active {
				child = visible[index+1].directory
			}
			d.fileBrowseColumn(c.Key([2]string{rootID, column.directory}), pane, column, child, active, min(228, width))
		}
	})
}

func (d *Desktop) fileBrowseColumn(c *ui.Context, pane *browser, column *fileColumn, child string, active bool, width float32) {
	colors := paletteColors(c)
	title := filesLabel(c, "column.results")
	if pane.browsesColumns() {
		title = path.Base(column.directory)
		if column.directory == "." {
			if root, ok := d.paneRoot(pane, pane.place.RootID); ok {
				title = root.Label()
			} else if workspace, ok := d.workspaceByID(pane.workspaceID); ok {
				title = workspace.Name
			}
		}
	}
	ui.Row(c).Width(max(120, width)).FillHeight().MinHeight(0).Shrink(0).Children(func() {
		ui.Column(c).Fill().MinHeight(0).MinWidth(0).Children(func() {
			ui.Row(c.Key("heading")).FillWidth().Height(29).Padding(0, 8).AlignItems(ui.Center).
				Background(colors.raised).Children(func() {
				ui.Text(c, title).SingleLine().MinWidth(0).Grow(1).Bold()
			})
			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(colors.divider)
			d.fileColumnList(c, pane, column, child, active)
		})
		ui.Box(c).Width(1).FillHeight().Shrink(0).Background(colors.divider)
	})
}

func (d *Desktop) fileColumnList(c *ui.Context, pane *browser, column *fileColumn, child string, active bool) {
	rows, selected := column.rows, &column.selected
	if active {
		rows, selected = pane.rows, &pane.selected
	}
	list := &column.list
	list.Selected = selected
	list.Selection = nil
	if active {
		list.Selection = &pane.fileKeys.selection
	}
	list.Key = func(index int) any { return rows[index].ID }
	list.Label = func(index int) string { return rows[index].Name }
	list.RowHeight = max(float32(d.pluginUI.settings.fileSizes().row), c.Theme().FontSize+12)
	list.KeepOffset = true
	if !active {
		column.selectBranch(child)
	}
	if len(rows) == 0 || !active && column.err != nil {
		d.emptyFileColumn(c, pane, column, active)
		return
	}
	entryAt := func(index int) library.Entry {
		if active {
			return d.entryAt(pane, index)
		}
		return d.fileEntryAt(pane, column, index)
	}
	choose := func(submit bool) {
		d.focusFilePane(pane)
		index := *selected
		if index < 0 || index >= len(rows) {
			return
		}
		ref := rows[index]
		if !active {
			column.branch = ""
			column.selectBranch(child)
			if ref.Directory {
				d.navigate(pane, pane.place.RootID, path.Join(column.directory, ref.Name))
			} else {
				d.navigatePath(pane, pathRequest{rootID: pane.place.RootID, input: column.directory,
					historyIndex: -1, selection: fileColumnSelection{id: ref.ID, submit: submit}})
			}
			return
		}
		if pane.fileKeys.selection.Len() > 1 {
			return
		}
		entry := entryAt(index)
		if ref.Directory && pane.browsesColumns() {
			d.navigate(pane, pane.place.RootID, path.Join(column.directory, ref.Name))
		} else if submit {
			d.submitFileEntry(pane, entry)
		}
	}
	list.DragRows = nil
	if active {
		list.DragRows = func(indices []int) any {
			if len(indices) == 1 && indices[0] >= 0 && indices[0] < len(rows) {
				return d.fileDragValue(pane, entryAt(indices[0]))
			}
			return nil
		}
	}
	colors := paletteColors(c)
	theme := *c.Theme()
	theme.Accent, theme.InactiveAccent, theme.AccentText = colors.selected, colors.selected, colors.text
	ui.Themed(c.Key("column-list-theme"), &theme).Fill().MinHeight(0).Background(ui.Transparent).Children(func() {
		keys := fileResultsKeys{handle: &list.Handle, list: list}
		surface := ui.List(c.Key("column-list"), list, len(rows), func(index int) {
			if active {
				d.dispatchFileResultsKeys(c, pane, &keys)
			}
			entry := entryAt(index)
			row := ui.Row(c).FillWidth().Height(list.RowHeight).MinWidth(0).Padding(0, 8).Gap(6).AlignItems(ui.Center)
			d.fileInfoHover(c, row, entry)
			if active {
				row.ContextMenu(func(menu *ui.Menu) {
					d.focusFilePane(pane)
					pane.chooseFileMenuRow(index)
					list.Choose(index)
					d.entryMenu(c, menu, pane, entry)
				})
				if entry.Directory {
					d.fileDrop(c, row, pane, entry)
				}
			}
			row.Children(func() {
				d.drawAssetIcon(c, entry, 15)
				name := ui.Text(c, entry.Name).SingleLine().Grow(1).MinWidth(0)
				if entry.Ignored {
					name.TextColor(colors.muted)
				}
				if active {
					d.fileDetailsAction(c, pane, entry, *selected == index && pane.fileKeys.selection.Has(rows[index].ID))
				}
				if entry.Directory && pane.browsesColumns() {
					drawApplicationIcon(c, d.customIcons(), "right", treeDisclosureClosed, 12)
				}
			})
		}).Fill().MinHeight(0).OnChange(func() {
			d.focusFilePane(pane)
			if column.pointerNavigation {
				column.pointerNavigation = false
				choose(false)
			}
		}).OnSubmit(func() {
			choose(true)
		})
		observe := func(event ui.InputEvent) {
			if event.Kind == ui.InputPointerDown {
				column.pointerNavigation = event.Button == 0 && event.Mods&(ui.Cmd|ui.Shift) == 0
			} else if event.Kind == ui.InputKeyDown {
				column.pointerNavigation = false
			}
		}
		if active {
			d.fileResultContextMenu(c, surface, pane)
			d.fileDrop(c, surface, pane, library.Entry{})
			keys.observe = observe
			d.bindFileResultsKeys(c, surface, pane, &keys)
		} else {
			surface.ObserveInput(observe)
		}
	})
}

func (d *Desktop) emptyFileColumn(c *ui.Context, pane *browser, column *fileColumn, active bool) {
	surface := ui.Column(c.Key("column-empty")).Fill().MinHeight(0).Gap(8).Padding(12)
	message := filesLabel(c, "files.loading")
	err := column.err
	if active {
		err = pane.columns.loadErr
		if pane.entries != nil || pane.cancel == nil {
			message = d.fileResultsMessage(c, pane)
		}
		d.folderContextMenu(c, surface, pane)
		d.fileDrop(c, surface, pane, library.Entry{})
		surface.Bind(&pane.emptyFiles).Focusable().OnClick(func() {
			d.focusFilePane(pane)
			pane.emptyFiles.Focus(c)
		})
		d.bindFileResultsKeys(c, surface, pane, &fileResultsKeys{handle: &pane.emptyFiles})
	} else if column.loaded {
		message = filesLabel(c, "folder.empty")
	}
	surface.Children(func() {
		if err != nil {
			ui.Text(c, filesLabel(c, "column.unavailable")).TextColor(c.Theme().TextMuted).Wrap()
			ui.Button(c, filesLabel(c, "refresh")).OnClick(func() { d.refreshPane(pane) })
			return
		}
		ui.Text(c, message).TextColor(c.Theme().TextMuted).Wrap()
	})
}
