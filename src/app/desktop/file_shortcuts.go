package desktop

import (
	"path"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

type fileKeyboardState struct {
	selection      ui.Selection[any]
	anchor         any
	ready          bool
	menuKey        bool
	contextOpen    bool
	results        *ui.Handle
	treeGeneration uint64
	treeRows       int
}

func (pane *browser) fileCursor() int {
	if pane.place.Mode == "Tree" {
		return pane.tree.selected
	}
	return pane.selected
}

func (pane *browser) fileRowCount() int {
	if pane.place.Mode == "Tree" {
		return pane.tree.outline.Rows()
	}
	return len(pane.rows)
}

func (pane *browser) fileRowKey(row int) any {
	if row < 0 || row >= pane.fileRowCount() {
		return nil
	}
	if pane.place.Mode == "Tree" {
		item := pane.tree.itemAt(row)
		if item.loading {
			return nil
		}
		return item
	}
	return pane.rows[row].ID
}

func (pane *browser) prepareFileSelection() {
	if pane.fileKeys.ready {
		return
	}
	pane.fileKeys.ready = true
	if key := pane.fileRowKey(pane.fileCursor()); key != nil {
		pane.fileKeys.selection.Add(key)
	}
}

func (pane *browser) clearFileSelection() {
	pane.fileKeys.selection.Clear()
	pane.fileKeys.anchor, pane.fileKeys.ready = nil, false
}

func (pane *browser) pruneFileSelection() {
	selection := &pane.fileKeys.selection
	if selection.Len() == 0 {
		return
	}
	visible := make(map[any]bool, selection.Len())
	for row := range pane.fileRowCount() {
		key := pane.fileRowKey(row)
		if key != nil && selection.Has(key) {
			visible[key] = true
		}
	}
	for key := range selection.All() {
		if !visible[key] {
			selection.Remove(key)
		}
	}
}

func (pane *browser) selectFileRow(row int, mods ui.Modifiers) {
	key := pane.fileRowKey(row)
	if key == nil {
		return
	}
	selection := &pane.fileKeys.selection
	switch {
	case mods&ui.Shift != 0:
		anchor := pane.fileCursor()
		if pane.fileKeys.anchor != nil {
			for index := range pane.fileRowCount() {
				if pane.fileRowKey(index) == pane.fileKeys.anchor {
					anchor = index
					break
				}
			}
		}
		if anchor < 0 {
			anchor = row
		}
		pane.fileKeys.anchor = pane.fileRowKey(anchor)
		selection.Clear()
		for index := min(anchor, row); index <= max(anchor, row); index++ {
			if item := pane.fileRowKey(index); item != nil {
				selection.Add(item)
			}
		}
	case mods&ui.Cmd != 0:
		if selection.Has(key) {
			selection.Remove(key)
		} else {
			selection.Add(key)
		}
		pane.fileKeys.anchor = key
	default:
		selection.Clear()
		selection.Add(key)
		pane.fileKeys.anchor = key
	}
}

func (pane *browser) chooseFileMenuRow(row int) {
	if key := pane.fileRowKey(row); key != nil && !pane.fileKeys.selection.Has(key) {
		pane.selectFileRow(row, 0)
	}
}

func shortcutSelectedEntry(pane *browser) (library.Entry, bool) {
	entry, found := selectedEntry(pane)
	if !found || pane.fileKeys.selection.Len() > 1 ||
		pane.fileKeys.ready && !pane.fileKeys.selection.Has(pane.fileRowKey(pane.fileCursor())) {
		return library.Entry{}, false
	}
	return entry, true
}

func (d *Desktop) fileCommand(c *ui.Context, pane *browser, id string, entry library.Entry) func() {
	session := d.paneSession(pane)
	if session == nil || d.closing || pane.pendingWorkspace != "" {
		return nil
	}
	_, hasSource := d.paneRoot(pane, entry.RootID)
	item := hasSource && pane.fileKeys.selection.Len() <= 1
	canChange := !d.fileOperationUnavailable()
	switch id {
	case "open":
		if item {
			return func() { d.openEntry(pane, entry) }
		}
	case "preview":
		if item && d.providers != nil && d.canPreview(entry) {
			return func() { d.openPreview(pane, entry, true) }
		}
	case "rename", "delete":
		if item && canChange && (id == "rename" && entry.ID >= 0 || id == "delete" && entry.ID > 0) {
			action := library.Rename
			if id == "delete" {
				action = library.Delete
			}
			return func() { d.beginFileAction(pane, action, entry) }
		}
	case "copy", "cut":
		if item && canChange && entry.ID > 0 && d.providers != nil && d.providers.ExplorerGeneration() != "" {
			return func() { d.stageFileClipboard(d.context, session, entry, id == "cut", d.reportClipboardError) }
		}
	case "paste":
		if d.providers != nil && d.canPasteFile(pane) {
			return func() { d.reportClipboardError(d.pasteFileClipboard(pane)) }
		}
	case "new_folder":
		if d.canPasteIntoPane(pane) {
			name := filesLabel(c, "file.new_name")
			return func() { d.beginFileAction(pane, library.NewFolder, library.Entry{Name: name}) }
		}
	case "copy_path":
		if item {
			return func() { d.copyPath(pane, entry) }
		}
	case "refresh":
		return session.Refresh
	case "undo_file":
		if d.canUndoFile(pane) {
			return func() { d.undoFile(pane) }
		}
	case "clear_search":
		if pane.search != "" {
			return func() { d.setFileSearch(pane, "") }
		}
	case "back", "forward", "parent":
		back, forward, up := d.filePaneNavigation(pane)
		switch id {
		case "back":
			return back
		case "forward":
			return forward
		default:
			return up
		}
	}
	return nil
}

func (d *Desktop) executeFocusedFileCommand(c *ui.Context, pane *browser, id string) {
	d.focusFilePane(pane)
	entry, selected := shortcutSelectedEntry(pane)
	if id == "copy_path" && !selected && pane.fileKeys.selection.Len() == 0 && pane.kind == "" && !pane.allRoots {
		entry = library.Entry{RootID: pane.place.RootID, Relative: path.Clean(pane.place.Directory), Directory: true}
	}
	if run := d.fileCommand(c, pane, id, entry); run != nil {
		run()
	}
}

func (d *Desktop) setFileSearch(pane *browser, value string) {
	d.focusFilePane(pane)
	pane.search = value
	pane.clearFileSelection()
	pane.selected, pane.tree.selected = -1, -1
	pane.fileKeys.ready = true
	d.refreshPane(pane)
}

type fileResultsKeys struct {
	handle        *ui.Handle
	list          *ui.ListState
	width         float32
	tile          float32
	height        float32
	columns, page int
	observe       func(ui.InputEvent)
	dispatched    bool
}

// The result control binds its handle before building its rows, then runs
// its default key handlers before returning. Resolve it from the first row
// so a replaced binding can take the input before those handlers.
func (d *Desktop) dispatchFileResultsKeys(c *ui.Context, pane *browser, target *fileResultsKeys) {
	if target.dispatched || !target.handle.Focused(c) || d.terminalFocused(c) || d.closing ||
		d.operation.open || d.preview.quick || d.addOpen || d.removeOpen || d.tasks.show ||
		d.fileImport != nil && d.fileImport.conflict || d.git.registration != nil && d.git.registration.open {
		return
	}
	surface := c.Resolve(*target.handle)
	if !surface.Valid() {
		return
	}
	target.dispatched = true
	target.columns, target.page = 1, 1
	if target.tile > 0 {
		bounds := surface.Bounds()
		width := bounds.W
		if width == 0 {
			width = target.width
		}
		gap := c.Theme().Space(2)
		target.columns = max(1, int((width-16+gap)/(target.tile+gap)))
		target.page = target.columns * max(1, int((bounds.H-8)/(target.height+gap)))
	}
	d.handleFileResultsKeys(c, surface, pane, *target)
}

func (d *Desktop) bindFileResultsKeys(c *ui.Context, surface ui.Element, pane *browser, target *fileResultsKeys) {
	pane.fileKeys.results = target.handle
	if d.shortcutFocus.returnTo == pane {
		d.shortcutFocus.returnTo = nil
		target.handle.Focus(c)
	}
	d.dispatchFileResultsKeys(c, pane, target)
	menuChords := currentChords(c, "context_menu")
	surface.ObserveInput(func(event ui.InputEvent) {
		if target.observe != nil {
			target.observe(event)
		}
		if event.Kind == ui.InputPointerDown {
			pane.fileKeys.menuKey = false
			if event.Mods&ui.Shift == 0 {
				pane.fileKeys.anchor = nil
			}
		} else if event.Kind == ui.InputKeyDown && target.handle.Focused(c) {
			pane.fileKeys.menuKey = matchesShortcut(menuChords, event.Mods, event.Key)
		}
	})
	if pane.fileKeys.contextOpen {
		ui.Box(c.Key("key-context-menu")).Absolute().Top(8).Left(12).Size(1, 1).PassThrough().Role(ui.RoleNone).
			PopoverMenuButton(func(menu *ui.Menu) {
				entry, _ := selectedEntry(pane)
				pane.chooseFileMenuRow(pane.fileCursor())
				d.focusFilePane(pane)
				d.entryMenu(c, menu, pane, entry)
			}, ui.PopoverMenuButtonOptions{Open: &pane.fileKeys.contextOpen})
	}
}

var fileResultCommands = []string{
	"move", "ends", "page", "range", "move_cursor", "toggle_selection", "select_all", "context_menu",
	"open", "preview", "rename", "copy", "cut", "paste", "delete", "new_folder", "copy_path",
	"undo_file", "back", "forward", "parent", "refresh", "clear_search",
}

func (d *Desktop) handleFileResultsKeys(c *ui.Context, surface ui.Element, pane *browser, target fileResultsKeys) {
	for _, id := range fileResultCommands {
		command, _ := shortcuts.Lookup(id)
		defaults := command.Defaults()
		chords := currentChords(c, id)
		for index, chord := range chords {
			if chord.Key == 0 || id == "context_menu" && matchesShortcut(defaults, chord.Modifiers(), chord.Key) {
				continue // Keep MyGo's row-anchored context menu for its native keys.
			}
			if !surface.Shortcut(chord.Modifiers(), chord.Key) {
				continue
			}
			switch {
			case command.Directional():
				d.moveFileCursor(pane, target, id, defaults[index].Key)
			case c.ShortcutRepeated():
			case id == "toggle_selection":
				pane.selectFileRow(pane.fileCursor(), ui.Cmd)
			case id == "select_all":
				for row := range pane.fileRowCount() {
					if key := pane.fileRowKey(row); key != nil {
						pane.fileKeys.selection.Add(key)
					}
				}
			case id == "context_menu":
				pane.fileKeys.contextOpen = true
			default:
				d.executeFocusedFileCommand(c, pane, id)
			}
		}
	}
	bindings := d.pluginUI.settings.values.Shortcuts
	for _, id := range fileResultCommands {
		if !bindings.Has(id) {
			continue
		}
		command, _ := shortcuts.Lookup(id)
		chords := bindings.Chords(id)
		for _, chord := range command.Defaults() {
			// A replaced chord must not fall through to the native list.
			if shortcuts.NativeResultKey(chord) && !matchesShortcut(chords, chord.Modifiers(), chord.Key) {
				surface.Shortcut(chord.Modifiers(), chord.Key)
			}
		}
	}
}

func (d *Desktop) fileResultContextMenu(c *ui.Context, surface ui.Element, pane *browser) {
	if entry, ok := selectedEntry(pane); pane.fileKeys.menuKey && ok && entry.RootID != "" {
		surface.ContextMenu(func(menu *ui.Menu) {
			pane.chooseFileMenuRow(pane.fileCursor())
			d.focusFilePane(pane)
			d.entryMenu(c, menu, pane, entry)
		})
		return
	}
	d.folderContextMenu(c, surface, pane)
}

func (d *Desktop) moveFileCursor(pane *browser, target fileResultsKeys, action string, direction ui.Key) {
	count, current := pane.fileRowCount(), pane.fileCursor()
	if count == 0 {
		return
	}
	grid := target.tile > 0
	columns, page := target.columns, target.page
	if !grid && target.list != nil {
		first, last := target.list.Visible()
		page = max(1, last-first)
	}
	to := max(current, 0)
	switch direction {
	case ui.KeyUp, ui.KeyDown:
		if current >= 0 {
			if direction == ui.KeyUp {
				to -= columns
			} else {
				to += columns
			}
		}
	case ui.KeyLeft, ui.KeyRight:
		if grid {
			if current >= 0 && direction == ui.KeyLeft {
				to--
			} else if current >= 0 {
				to++
			}
		} else if pane.place.Mode == "Tree" && action == "move" {
			to = treeCursorNeighbor(pane, current, direction == ui.KeyRight)
		} else {
			return
		}
	case ui.KeyHome:
		to = 0
	case ui.KeyEnd:
		to = count - 1
	case ui.KeyPageUp:
		to -= page
	case ui.KeyPageDown:
		to += page
	}
	if to < 0 && (direction == ui.KeyLeft || direction == ui.KeyRight) && !grid {
		return
	}
	to = min(max(0, to), count-1)
	switch action {
	case "range":
		pane.selectFileRow(to, ui.Shift)
	case "move_cursor":
	default:
		pane.selectFileRow(to, 0)
	}
	d.focusFilePane(pane)
	if grid {
		pane.selected = to
		pane.grid.ScrollIntoView(to)
	} else if target.list != nil {
		target.list.Choose(to)
		target.list.ScrollIntoView(to)
	}
}

func treeCursorNeighbor(pane *browser, current int, forward bool) int {
	tree := &pane.tree
	if current < 0 {
		return -1
	}
	item := tree.itemAt(current)
	if item.loading {
		return -1
	}
	open := tree.outline.Open.Has(item)
	if forward {
		if !open && tree.entry(item).Directory {
			tree.outline.Open.Add(item)
		} else if open && current+1 < tree.outline.Rows() && tree.outline.Depth(current+1) > tree.outline.Depth(current) {
			return current + 1
		}
	} else if open {
		tree.outline.Open.Remove(item)
	} else {
		depth := tree.outline.Depth(current)
		for row := current - 1; row >= 0; row-- {
			if tree.outline.Depth(row) < depth {
				return row
			}
		}
	}
	return -1
}
