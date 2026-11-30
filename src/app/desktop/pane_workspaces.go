package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func (d *Desktop) workspace() (library.Workspace, bool) {
	return d.workspaceByID(d.settings.Active)
}

func (d *Desktop) workspaceByID(id string) (library.Workspace, bool) {
	for _, workspace := range d.settings.Workspaces {
		if workspace.ID == id {
			return workspace, true
		}
	}
	return library.Workspace{}, false
}

func (d *Desktop) isCurrentPane(pane *browser) bool {
	group := d.filePanes[d.settings.Active]
	return pane != nil && group != nil && group.browsers[pane.paneID] == pane
}

func (d *Desktop) paneSession(pane *browser) *library.Session {
	if !d.isCurrentPane(pane) {
		return nil
	}
	return d.readyWorkspaceSession(pane.workspaceID)
}

func (d *Desktop) readyWorkspaceSession(id string) *library.Session {
	if id == d.retiringWorkspace {
		return nil
	}
	open := d.sessions[id]
	if open == nil {
		return nil
	}
	select {
	case <-open.done:
		if open.value != nil && open.value.Context.Err() == nil {
			return open.value
		}
	default:
	}
	return nil
}

func (d *Desktop) paneRoot(pane *browser, id string) (library.Root, bool) {
	if session := d.paneSession(pane); session != nil {
		for _, root := range session.Workspace.Roots {
			if root.ID == id {
				return root, true
			}
		}
	}
	return library.Root{}, false
}

func (d *Desktop) startingPlace(workspace library.Workspace) (library.ViewState, bool) {
	place, restored := d.settings.Views[workspace.ID]
	if place.RootID == "" && len(workspace.Roots) > 0 {
		place.RootID = workspace.Roots[0].ID
		place.Directory = "."
	}
	if place.Mode == "" {
		place.Mode = d.pluginUI.settings.values.FileLayout
	}
	return place, restored
}

func (d *Desktop) activate(id string) {
	d.closePreview()
	d.closeGitPage()
	d.session = nil
	d.scanning = false
	d.focused = nil
	d.status = ""
	d.shellPage = ""
	d.settings.Active = id
	workspace, ok := d.workspace()
	if !ok {
		return
	}
	if d.filePanes[id] == nil && len(workspace.Roots) > 0 {
		if saved, exists := d.settings.PaneLayouts[id]; exists {
			d.filePanes[id] = d.restoreFilePaneGroup(id, saved)
		} else {
			place, restored := d.startingPlace(workspace)
			group := newFilePaneGroup(id, place)
			if !restored {
				group.startupPage = d.pluginUI.settings.values.StartupPage
			}
			d.filePanes[id] = group
		}
	}
	if group := d.filePanes[id]; group != nil {
		d.focused = group.browsers[group.focused]
	}
	if pane := d.browser(); pane != nil && pane.kind != "" {
		d.shellPage = pane.collectionProvider
	}
	if group := d.filePanes[id]; group != nil {
		page := preferences.PageForWorkspaceFeature(d.presentations[id].FeatureType)
		if page == "git" {
			d.shellPage = page
			group.startupPage = page
		} else if page != "" && page != d.shellPage {
			group.startupPage = page
		}
	}
	d.status = "gasset.app.pane.loading"
	d.requestWorkspaceSession(id)
	if d.filePanes[id] == nil {
		return
	}
	scopes := map[string]bool{id: true}
	for _, pane := range d.filePanes[id].browsers {
		if !scopes[pane.workspaceID] {
			scopes[pane.workspaceID] = true
			d.requestWorkspaceSession(pane.workspaceID)
		}
	}
}

func (d *Desktop) requestWorkspaceSession(id string) {
	if id == d.retiringWorkspace {
		return
	}
	if open := d.sessions[id]; open != nil {
		d.showSession(id, open)
		return
	}
	ctx, cancel := context.WithCancel(d.context)
	open := &sessionOpen{done: make(chan struct{}), cancel: cancel}
	d.sessions[id] = open
	go func() {
		open.value, open.err = d.runtime.Session(ctx, id, func(status library.ScanStatus) {
			d.queueTreeNotification(id, open, library.CatalogChangeBatch{}, &status)
		})
		if open.err == nil {
			open.stopChanges, _ = open.value.SubscribeCatalogChanges(func(batch library.CatalogChangeBatch) {
				d.queueTreeNotification(id, open, batch, nil)
			})
		}
		close(open.done)
		d.window.Update(func() { d.showSession(id, open) })
	}()
}

func (d *Desktop) workspaceScanChanged(id string, open *sessionOpen, status library.ScanStatus) {
	if d.sessions[id] != open || id == d.retiringWorkspace || d.closing {
		return
	}
	if !status.Running && d.preview.session != nil && d.preview.session.Workspace.ID == id {
		d.refreshArtboardPreview(d.preview.session)
		d.refreshArtboardCanvasPicker()
	}
	if d.settings.Active == id {
		d.scanning = status.Running
		if status.Err != nil {
			d.report(status.Err)
		}
	}
	for home, group := range d.filePanes {
		for _, pane := range group.browsers {
			if pane.workspaceID == id {
				if !status.Running {
					if pane.place.Mode != "Tree" || !pane.hasTreeSnapshot() {
						pane.filesDirty = true
					}
				}
				if home != d.settings.Active {
					continue
				}
				if pane.watchesTree() {
					if !status.Running && status.Err == nil && pane.treeNeedsBootstrap() && d.treeDisplayed(pane) {
						d.refreshPane(pane)
					}
				} else if !status.Running || !directoryBrowserKind(pane.kind) {
					d.refreshPane(pane)
				}
			}
		}
	}
}

func (d *Desktop) showSession(id string, open *sessionOpen) {
	if d.closing || id == d.retiringWorkspace || d.sessions[id] != open {
		return
	}
	select {
	case <-open.done:
	default:
		return
	}
	if open.err != nil {
		delete(d.sessions, id)
		open.cancel()
	}
	showError := d.settings.Active == id
	if showError && open.err == nil {
		d.session = open.value
		status := open.value.Status()
		d.scanning = status.Running
		d.report(status.Err)
	}
	for home, group := range d.filePanes {
		for _, pane := range group.browsers {
			if pane.pendingWorkspace == id {
				pane.pendingWorkspace = ""
				if home == d.settings.Active {
					showError = true
				}
				if open.err == nil {
					pane = d.replacePaneWorkspace(group, pane, open.value.Workspace)
					d.savePaneLayout(home, group)
				}
			}
			if home == d.settings.Active && pane.workspaceID == id && open.err == nil {
				d.refreshSwitchedPane(pane)
			}
		}
	}
	if open.err != nil {
		if showError {
			d.report(open.err)
		}
		return
	}
	d.prepareWorkspaceFileFilters(id, open)
	if d.settings.Active != id {
		if pane := d.browser(); pane != nil && pane.workspaceID == id {
			d.resumeDocumentPage(pane)
		}
		return
	}
	group := d.filePanes[id]
	if group != nil && group.startupPage != "" {
		page := group.startupPage
		group.startupPage = ""
		for _, feature := range shellFeatures {
			if feature.id == page && feature.id != "files" {
				if _, enabled := d.providers.Find(feature.id); enabled {
					d.openFeature(feature.id, feature.title, feature.typeID)
				}
				break
			}
		}
	}
	d.resumeDocumentPage(d.browser())
}

func (d *Desktop) switchPaneWorkspace(pane *browser, id string) {
	if d.closing || d.workspaceChange != nil || !d.isCurrentPane(pane) || pane.pendingWorkspace != "" {
		return
	}
	if id == pane.workspaceID {
		return
	}
	workspace, ok := d.workspaceByID(id)
	if !ok || len(workspace.Roots) == 0 {
		d.report(errors.New("workspace has no mounted folder"))
		return
	}
	pane.pendingWorkspace = id
	d.requestWorkspaceSession(id)
}

func (d *Desktop) replacePaneWorkspace(group *filePaneGroup, pane *browser, workspace library.Workspace) *browser {
	place, _ := d.startingPlace(workspace)
	return d.replacePaneAt(group, pane, workspace.ID, place)
}

func (d *Desktop) replacePaneAt(group *filePaneGroup, pane *browser, workspaceID string, place library.ViewState) *browser {
	updated := newFileBrowser(pane.paneID, workspaceID, place)
	updated.kind, updated.allRoots = pane.kind, pane.allRoots
	updated.collectionLabel, updated.collectionProvider = pane.collectionLabel, pane.collectionProvider
	if d.preview.pane == pane {
		d.closePreview()
	}
	if d.focused == pane {
		d.focused = updated
	}
	pane.retire()
	group.browsers[updated.paneID] = updated
	return updated
}

func (d *Desktop) detachWorkspacePanes(id string) {
	if group := d.filePanes[id]; group != nil {
		for _, pane := range group.browsers {
			pane.retire()
		}
	}
	delete(d.filePanes, id)
	for home, group := range d.filePanes {
		workspace, ok := d.workspaceByID(home)
		if !ok || len(workspace.Roots) == 0 {
			continue
		}
		changed := false
		for _, paneID := range group.layout.paneIDs() {
			pane := group.browsers[paneID]
			if pane.pendingWorkspace == id {
				pane.pendingWorkspace = ""
			}
			if pane.workspaceID != id {
				continue
			}
			changed = true
			next, pruned := group.layout.close(paneID)
			if !pruned {
				d.refreshPane(d.replacePaneWorkspace(group, pane, workspace))
				continue
			}
			if d.preview.pane == pane {
				d.closePreview()
			}
			if d.focused == pane {
				d.focused = group.browsers[next]
			}
			if group.focused == paneID {
				group.focused = next
			}
			group.remove(paneID)
			group.pruneDividers()
		}
		if changed {
			d.savePaneLayout(home, group)
		}
	}
}
