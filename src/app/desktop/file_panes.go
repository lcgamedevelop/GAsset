package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type filePaneGroup struct {
	layout      *paneLayout
	browsers    map[string]*browser
	splits      map[string]*fileDivider
	startupPage string
	focused     string
}

type fileDivider struct {
	position float32
	length   float32
}

func newFilePaneGroup(workspace string, place library.ViewState) *filePaneGroup {
	layout := newPaneLayout()
	id := layout.root.id
	return &filePaneGroup{
		layout:   layout,
		browsers: map[string]*browser{id: newFileBrowser(id, workspace, place)},
		splits:   make(map[string]*fileDivider),
		focused:  id,
	}
}

func newFileBrowser(id, workspace string, place library.ViewState) *browser {
	return &browser{paneID: id, workspaceID: workspace, place: place, history: []library.ViewState{place}, selected: -1}
}

func (group *filePaneGroup) first() *browser {
	return group.browsers[group.layout.root.edgePane(paneSplitRight, false)]
}

func (group *filePaneGroup) remove(id string) {
	if pane := group.browsers[id]; pane != nil {
		pane.retire()
	}
	delete(group.browsers, id)
}

func (pane *browser) retire() {
	pane.tree.stop()
	pane.pathNav.clear()
	pane.columns = fileColumnView{}
	if pane.cancel != nil {
		pane.cancel()
	}
	for _, view := range pane.diagrams {
		if view.cancel != nil {
			view.cancel()
		}
	}
	pane.revision++
}

func (group *filePaneGroup) pruneDividers() {
	var remaining []*paneLayoutNode
	remaining = append(remaining, group.layout.root)
	active := make(map[string]bool)
	for len(remaining) > 0 {
		n := remaining[len(remaining)-1]
		remaining = remaining[:len(remaining)-1]
		if !n.leaf() {
			active[n.id] = true
			remaining = append(remaining, n.first, n.second)
		}
	}
	for id := range group.splits {
		if !active[id] {
			delete(group.splits, id)
		}
	}
}

func (d *Desktop) renderFilePanes(c *ui.Context, group *filePaneGroup, node *paneLayoutNode, width, height float32) {
	c = c.Key(node.id)
	if node.leaf() {
		d.filePane(c, group.browsers[node.id], width, height)
		return
	}
	vertical := node.direction == paneSplitDown
	length := width
	if vertical {
		length = height
	}
	first, _, second := node.lengths(length)
	divider := group.splits[node.id]
	if divider == nil {
		divider = &fileDivider{position: first, length: length}
		group.splits[node.id] = divider
	} else if divider.length != length {
		divider.position, divider.length = first, length
	}
	var split ui.Element
	if vertical {
		split = ui.SplitVertical(c, &divider.position,
			func() { d.renderFilePanes(c, group, node.first, width, first) },
			func() { d.renderFilePanes(c, group, node.second, width, second) })
	} else {
		split = ui.Split(c, &divider.position,
			func() { d.renderFilePanes(c, group, node.first, first, height) },
			func() { d.renderFilePanes(c, group, node.second, second, height) })
	}
	split.Fill().MinWidth(0).MinHeight(0).SplitReset((length - paneDividerWidth) / 2).OnChange(func() {
		if node.resize(length, divider.position) {
			d.savePaneLayout(d.settings.Active, group)
		}
		divider.position, _, _ = node.lengths(length)
		c.Invalidate()
	})
}

func (d *Desktop) splitFilePane(pane *browser, direction paneSplitDirection) {
	group := d.filePanes[d.settings.Active]
	if group == nil || group.browsers[pane.paneID] != pane || pane.pendingWorkspace != "" || d.paneSession(pane) == nil {
		return
	}
	id, ok := group.layout.split(pane.paneID, direction)
	if !ok {
		return
	}
	newPane := newFileBrowser(id, pane.workspaceID, pane.place)
	group.browsers[id] = newPane
	d.focusFilePane(newPane)
	d.refreshPane(newPane)
}

func (d *Desktop) closeFilePane(pane *browser) {
	group := d.filePanes[d.settings.Active]
	if group == nil || group.browsers[pane.paneID] != pane || pane.pendingWorkspace != "" {
		return
	}
	next, ok := group.layout.close(pane.paneID)
	if !ok {
		return
	}
	if d.browser() == pane {
		d.focusFilePane(group.browsers[next])
	}
	if d.preview.pane == pane {
		d.closePreview()
	}
	group.remove(pane.paneID)
	group.pruneDividers()
	d.savePaneLayout(d.settings.Active, group)
}

func (d *Desktop) keepOnlyFilePane(pane *browser) {
	group := d.filePanes[d.settings.Active]
	if group == nil || group.browsers[pane.paneID] != pane || pane.pendingWorkspace != "" {
		return
	}
	closed, ok := group.layout.keepOnly(pane.paneID)
	if !ok {
		return
	}
	for _, id := range closed {
		if d.preview.pane == group.browsers[id] {
			d.closePreview()
		}
		group.remove(id)
	}
	group.pruneDividers()
	d.focusFilePane(pane)
	d.savePaneLayout(d.settings.Active, group)
}

func (d *Desktop) otherFilePane(source *browser) *browser {
	group := d.filePanes[d.settings.Active]
	if group == nil || len(group.browsers) != 2 || group.browsers[source.paneID] != source {
		return nil
	}
	for _, pane := range group.browsers {
		if pane != source {
			return pane
		}
	}
	return nil
}
