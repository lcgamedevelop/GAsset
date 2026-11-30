package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
)

var (
	treeDisclosureClosed = loadFileTreeIcon(rendering.TreeDisclosureClosed)
	treeDisclosureOpen   = loadFileTreeIcon(rendering.TreeDisclosureOpen)
	treeFolderClosed     = loadFileTreeIcon(rendering.TreeFolderClosed)
	treeFolderOpen       = loadFileTreeIcon(rendering.TreeFolderOpen)
)

func loadFileTreeIcon(name string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + rendering.FileTreeIcon(name) + `</svg>`))
}

func (d *Desktop) outlineView(c *ui.Context, pane *browser, width float32) {
	tree := &pane.tree
	tree.rendered = d.treeFrame
	tree.outline.List.Selected = &tree.selected
	tree.outline.List.Selection = &pane.fileKeys.selection
	tree.outline.List.Sort = &pane.order
	tree.outline.List.RowHeight = max(float32(d.pluginUI.settings.fileSizes().row), c.Theme().FontSize+12)
	tree.outline.List.Label = func(row int) string { return tree.entry(tree.itemAt(row)).Name }
	tree.outline.List.DragRows = func(rows []int) any {
		if len(rows) != 1 || rows[0] >= tree.outline.Rows() {
			return nil
		}
		entry, ok := tree.actionEntry(tree.itemAt(rows[0]))
		if !ok {
			return nil
		}
		return d.fileDragValue(pane, entry)
	}
	tree.outline.List.CellMenu = func(menu *ui.Menu, row, _ int) {
		if row < 0 || row >= tree.outline.Rows() {
			return
		}
		if entry, ok := tree.actionEntry(tree.itemAt(row)); ok {
			pane.chooseFileMenuRow(row)
			tree.selected = row
			d.focusFilePane(pane)
			d.entryMenu(c, menu, pane, entry)
		}
	}
	columns := d.localizedFileColumns(c, pane, width)
	reserveInfo := !d.pluginUI.settings.values.FileInfoOnHover
	var prefix ui.Element
	tree.outline.Prefix = func(row ui.OutlineRow) {
		// MyGo applies header resizing before it builds the outline body.
		name := columns[0]
		nameWidth := name.Width
		if resized := tree.outline.List.Columns.Widths[name.ID]; resized > 0 {
			nameWidth = resized
		}
		prefix = d.outlineDropPrefix(c, row, min(max(name.MinWidth, nameWidth), name.MaxWidth), reserveInfo)
	}
	tree.outline.List.HeaderCell = fileTableSortHints(c, columns, &pane.order)
	var separators []ui.Element
	var roots []treeItem
	if branch := tree.branches[tree.root]; branch != nil {
		roots = branch.items
	}
	keys := fileResultsKeys{handle: &tree.outline.List.Handle, list: &tree.outline.List}
	outline := ui.OutlineTable(c.Key("file-tree"), &tree.outline, columns, roots, func(item treeItem) []treeItem {
		node := tree.nodes[item.key]
		if item.loading || node == nil || !node.ref.Directory {
			return nil
		}
		branch := tree.branches[item.key]
		if tree.outline.Open.Has(item) {
			branch = tree.branch(item.key)
			if !branch.open {
				branch.open, branch.failed = true, false
			}
		} else if branch != nil {
			branch.open = false
		}
		if branch != nil && (branch.items != nil || branch.failed) {
			if branch.failed && branch.items == nil {
				return []treeItem{}
			}
			return branch.items
		}
		return []treeItem{{key: item.key, loading: true}}
	}, func(item treeItem, col int) {
		d.dispatchFileResultsKeys(c, pane, &keys)
		if item.loading {
			if col == 0 {
				prefix = ui.Element{}
				cell := ui.Row(c).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).
					Justify(columns[col].Align).Children(func() {
					ui.Text(c, filesLabel(c, "files.loading")).SingleLine().MinWidth(0).TextColor(c.Theme().TextMuted)
				})
				if item != tree.outline.Item(tree.outline.Rows()-1) {
					separators = append(separators, cell)
				}
			}
			return
		}
		entry := tree.entry(item)
		_, actionable := tree.actionEntry(item)
		if !actionable {
			entry.ID = -1
		}
		var folderArtwork *ui.SVG
		if col == 0 {
			if entry.Directory {
				d.fileDrop(c, prefix, pane, entry)
				folderArtwork = treeFolderClosed
				if tree.outline.Open.Has(item) {
					folderArtwork = treeFolderOpen
				}
			}
			prefix = ui.Element{}
		}
		selected := pane.fileKeys.selection.Has(item) && item == tree.itemAt(tree.selected)
		cell := d.fileTableCell(c, pane, entry, columns[col], folderArtwork, selected)
		if col == 0 && item != tree.outline.Item(tree.outline.Rows()-1) {
			separators = append(separators, cell)
		}
	}).Grow(1).OnChange(func() {
		d.focusFilePane(pane)
		d.sortTable(pane)
	}).OnSubmit(func() {
		d.focusFilePane(pane)
		if _, ok := shortcutSelectedEntry(pane); ok {
			d.submitTreeEntry(pane, tree.itemAt(tree.selected))
		}
	})
	if tree.restorePosition() {
		c.AnimationFrame()
	}
	if pane.fileKeys.treeGeneration != tree.outline.Generation || pane.fileKeys.treeRows != tree.outline.Rows() {
		pane.fileKeys.treeGeneration, pane.fileKeys.treeRows = tree.outline.Generation, tree.outline.Rows()
		pane.pruneFileSelection()
	}
	d.requestVisibleTreeWork(pane)
	d.folderContextMenu(c, outline, pane)
	drawFileTableSeparators(c, &separators)
	tree.outline.Prefix = nil
	d.fileDrop(c, outline, pane, library.Entry{})
	d.bindFileResultsKeys(c, outline, pane, &keys)
}

// The prefix includes the disclosure arrow in the directory's drop target.
func (d *Desktop) outlineDropPrefix(c *ui.Context, row ui.OutlineRow, nameWidth float32, reserveInfo bool) ui.Element {
	const leading, trailing, disclosure, captionReserve = 8, 4, 16, 12
	// Budget against the table's own horizontal cell padding.
	reserved := 2*c.Theme().Space(2.5) + leading + trailing + disclosure + fileTableIconSize + fileTableCellGap + captionReserve
	if reserveInfo {
		reserved += fileDetailsButtonSize + fileTableCellGap
	}
	indent := min(float32(row.Depth)*disclosure, max(0, nameWidth-reserved))
	prefix := ui.Row(c).FillHeight().AlignItems(ui.Center).Padding(0, trailing, 0, leading).Shrink(0)
	prefix.Children(func() {
		ui.Box(c).Width(indent).Shrink(0)
		arrow := row.Arrow().Size(disclosure, disclosure)
		if row.Branch {
			role, icon := "right", treeDisclosureClosed
			if row.Open {
				role, icon = "down", treeDisclosureOpen
			}
			arrow.Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				drawApplicationIcon(c, d.customIcons(), role, icon, 12).PassThrough()
			})
		}
	})
	return prefix
}
