package desktop

import (
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type paneLayoutWriter struct {
	pendingMu    sync.Mutex
	commitMu     sync.Mutex
	pending      map[string]workspaceViewUpdate
	sidebarWidth *float32
	wake         chan struct{}
	done         chan struct{}
}

type workspaceViewUpdate struct {
	layout       *library.WorkspacePaneLayout
	presentation *library.WorkspacePresentation
}

func (d *Desktop) startPaneLayoutWriter() {
	writer := &paneLayoutWriter{
		pending: make(map[string]workspaceViewUpdate),
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	d.paneWrites = writer
	go func() {
		defer close(writer.done)
		for {
			select {
			case <-d.context.Done():
				d.flushPaneLayouts()
				return
			case <-writer.wake:
			}
			timer := time.NewTimer(125 * time.Millisecond)
			select {
			case <-timer.C:
				d.flushPaneLayouts()
			case <-d.context.Done():
				timer.Stop()
				d.flushPaneLayouts()
				return
			}
		}
	}()
}

func (d *Desktop) flushPaneLayouts() {
	writer := d.paneWrites
	if writer == nil {
		return
	}
	writer.commitMu.Lock()
	defer writer.commitMu.Unlock()
	writer.pendingMu.Lock()
	batch := writer.pending
	sidebarWidth := writer.sidebarWidth
	writer.pending = make(map[string]workspaceViewUpdate)
	writer.sidebarWidth = nil
	writer.pendingMu.Unlock()
	if sidebarWidth != nil {
		if err := d.windowState.saveSidebarWidth(d.windowStateKey, *sidebarWidth); err != nil {
			d.window.Update(func() {
				if !d.closing {
					d.report(err)
				}
			})
		}
	}
	for workspace, update := range batch {
		var err error
		if update.layout != nil {
			err = d.store.SavePaneLayout(workspace, *update.layout)
		}
		if update.presentation != nil {
			presentationErr := d.store.SavePresentation(workspace, *update.presentation)
			if err == nil {
				err = presentationErr
			}
		}
		if err != nil {
			d.window.Update(func() {
				if !d.closing && d.settings.Active == workspace {
					d.report(err)
				}
			})
		}
	}
}

func (d *Desktop) savePaneLayout(workspace string, group *filePaneGroup) {
	if d.closing || group == nil || d.paneWrites == nil {
		return
	}
	layout := group.snapshot()
	d.paneWrites.queue(workspace, workspaceViewUpdate{layout: &layout})
}

func (d *Desktop) saveWorkspacePresentation(workspace string, value library.WorkspacePresentation) {
	if workspace == "" || d.closing || d.paneWrites == nil || value == d.presentations[workspace] {
		return
	}
	d.presentations[workspace] = value
	d.paneWrites.queue(workspace, workspaceViewUpdate{presentation: &value})
}

func (writer *paneLayoutWriter) queue(workspace string, update workspaceViewUpdate) {
	writer.pendingMu.Lock()
	previous := writer.pending[workspace]
	if update.layout == nil {
		update.layout = previous.layout
	}
	if update.presentation == nil {
		update.presentation = previous.presentation
	}
	writer.pending[workspace] = update
	writer.pendingMu.Unlock()
	writer.signal()
}

func (writer *paneLayoutWriter) queueSidebarWidth(width float32) {
	writer.pendingMu.Lock()
	writer.sidebarWidth = &width
	writer.pendingMu.Unlock()
	writer.signal()
}

func (writer *paneLayoutWriter) signal() {
	select {
	case writer.wake <- struct{}{}:
	default:
	}
}

func (group *filePaneGroup) snapshot() library.WorkspacePaneLayout {
	return library.WorkspacePaneLayout{
		Root: group.snapshotNode(group.layout.root), Focused: group.focused, NextID: group.layout.nextID,
	}
}

func (group *filePaneGroup) snapshotNode(node *paneLayoutNode) library.PaneLayoutNode {
	result := library.PaneLayoutNode{ID: node.id, Direction: string(node.direction), Ratio: node.ratio}
	if node.leaf() {
		pane := group.browsers[node.id]
		result.WorkspaceID, result.View = pane.workspaceID, pane.place
		return result
	}
	first, second := group.snapshotNode(node.first), group.snapshotNode(node.second)
	result.First, result.Second = &first, &second
	return result
}

func (d *Desktop) restoreFilePaneGroup(owner string, saved library.WorkspacePaneLayout) *filePaneGroup {
	group := &filePaneGroup{
		layout:   &paneLayout{nextID: saved.NextID},
		browsers: make(map[string]*browser),
		splits:   make(map[string]*fileDivider),
		focused:  saved.Focused,
	}
	group.layout.root = d.restoreFilePaneNode(group, owner, saved.Root)
	return group
}

func (d *Desktop) restoreFilePaneNode(group *filePaneGroup, owner string, saved library.PaneLayoutNode) *paneLayoutNode {
	node := &paneLayoutNode{id: saved.ID, direction: paneSplitDirection(saved.Direction), ratio: saved.Ratio}
	if saved.First != nil {
		node.first = d.restoreFilePaneNode(group, owner, *saved.First)
		node.second = d.restoreFilePaneNode(group, owner, *saved.Second)
		return node
	}
	workspace := saved.WorkspaceID
	if workspace == "" {
		workspace = owner
	}
	place := saved.View
	if place.Directory == "" {
		place.Directory = "."
	}
	if place.Mode == "" {
		place.Mode = d.pluginUI.settings.values.FileLayout
	}
	group.browsers[node.id] = newFileBrowser(node.id, workspace, place)
	return node
}

func (d *Desktop) focusFilePane(pane *browser) {
	if !d.isCurrentPane(pane) {
		return
	}
	d.focused = pane
	group := d.filePanes[d.settings.Active]
	if group.focused == pane.paneID {
		return
	}
	group.focused = pane.paneID
	d.savePaneLayout(d.settings.Active, group)
}
