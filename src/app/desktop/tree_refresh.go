package desktop

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"sync"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type treeNotification struct {
	workspace string
	batch     library.CatalogChangeBatch
	status    *library.ScanStatus
}

type treeChangeDispatcher struct {
	mu        sync.Mutex
	pending   map[*sessionOpen]treeNotification
	scheduled bool
}

func (d *Desktop) queueTreeNotification(workspace string, open *sessionOpen,
	batch library.CatalogChangeBatch, status *library.ScanStatus) {
	dispatch := &d.treeChanges
	dispatch.mu.Lock()
	if dispatch.pending == nil {
		dispatch.pending = make(map[*sessionOpen]treeNotification)
	}
	message := dispatch.pending[open]
	message.workspace = workspace
	if !batch.Empty() {
		message.batch.Merge(batch)
		open.published.Store(max(open.published.Load(), batch.Revision))
	}
	if status != nil {
		if message.status != nil && status.Err == nil && message.status.Err != nil {
			status = &library.ScanStatus{Running: status.Running, Err: message.status.Err}
		}
		message.status = status
	}
	dispatch.pending[open] = message
	start := !dispatch.scheduled
	dispatch.scheduled = true
	dispatch.mu.Unlock()
	if start {
		// The session callback must return without waiting for the window.
		go mygo.RunOnMain(d.dispatchTreeNotifications)
	}
}

func (d *Desktop) dispatchTreeNotifications() {
	dispatch := &d.treeChanges
	dispatch.mu.Lock()
	pending := dispatch.pending
	dispatch.pending, dispatch.scheduled = nil, false
	dispatch.mu.Unlock()
	for open, message := range pending {
		id := message.workspace
		if d.closing || d.retiringWorkspace == id || d.sessions[id] != open {
			continue
		}
		d.workspaceFileFilterIndexChanged(id, open, message.batch, message.status)
		if !message.batch.Empty() {
			d.applyTreeChanges(id, message.batch)
		}
		if message.status != nil {
			status := *message.status
			if d.showsScanStatus(id, status) {
				d.window.Update(func() { d.workspaceScanChanged(id, open, status) })
			} else {
				d.workspaceScanChanged(id, open, status)
			}
		}
	}
}

func (d *Desktop) showsScanStatus(id string, status library.ScanStatus) bool {
	if d.preview.session != nil && d.preview.session.Workspace.ID == id {
		return !status.Running
	}
	if d.settings.Active == id && (d.git.show || d.browser() == nil || status.Err != nil) {
		return true
	}
	if group := d.filePanes[d.settings.Active]; group != nil {
		for _, pane := range group.browsers {
			if pane.workspaceID == id && (!pane.watchesTree() || pane.tree.generation == "") {
				return true
			}
		}
	}
	return false
}

func (d *Desktop) applyTreeChanges(workspace string, batch library.CatalogChangeBatch) {
	for _, group := range d.filePanes {
		for _, pane := range group.browsers {
			if pane.workspaceID != workspace || pane.place.Mode != "Tree" {
				continue
			}
			if !pane.hasTreeSnapshot() {
				if pane.treeNeedsBootstrap() && d.treeDisplayed(pane) &&
					len(batch.Paths)+len(batch.LiveScopes)+len(batch.RecoveryScopes) != 0 {
					d.refreshPane(pane)
				}
				continue
			}
			if pane.tree.generation != batch.Generation {
				continue
			}
			pane.tree.markDirty(batch, d.settings.Sort.Field, d.pluginUI.settings.values.ShowHidden)
			d.requestVisibleTreeWork(pane)
		}
	}
}

func (t *outlineState) markDirty(batch library.CatalogChangeBatch, sort library.SortField, hidden bool) {
	revision := max(1, batch.Revision)
	order := library.CatalogMembership
	switch sort {
	case library.SortSize:
		order |= library.CatalogSize
	case library.SortModified:
		order |= library.CatalogModified
	}
	invalidate := func(branch *treeBranch) {
		if branch != nil && revision > branch.dirty {
			branch.dirty, branch.failed = revision, false
			branch.revision = max(branch.revision, revision)
		}
	}
	for _, change := range batch.Paths {
		key := change.Path
		node := t.nodes[key]
		if node != nil && revision > node.dirty {
			node.dirty, node.failed = revision, false
		}
		if change.Fields&library.CatalogMembership != 0 {
			invalidate(t.branches[key])
		}
		parent := key.Parent()
		branch := t.branches[parent]
		if branch != nil {
			branch.revision = max(branch.revision, revision)
		}
		if change.Fields&order != 0 || parent == t.root && node != nil && !node.ref.Directory && change.Fields&library.CatalogSize != 0 {
			invalidate(branch)
			if branch != nil && len(branch.names) < metadataPage {
				if branch.names == nil {
					branch.names = make(map[string]struct{})
				}
				branch.names[path.Base(key.Relative)] = struct{}{}
			}
		}
	}

	for _, scopes := range []struct {
		directories []library.MountedPathKey
		live        bool
	}{{batch.LiveScopes, true}, {batch.FailedScopes, false}, {batch.RecoveryScopes, false}} {
		for _, scope := range scopes.directories {
			for key, branch := range t.branches {
				if key.Within(scope) {
					invalidate(branch)
					for _, child := range branch.items {
						node := t.nodes[child.key]
						if node != nil && revision > node.dirty && (!scopes.live || hidden || node.ref.ID < 0) {
							node.dirty, node.failed = revision, false
						}
					}
				} else if !scopes.live && scope.Within(key) {
					invalidate(branch)
				}
			}
			if !scopes.live {
				for key := scope; key.Within(t.root) && key != t.root; key = key.Parent() {
					if node := t.nodes[key]; node != nil && revision > node.dirty {
						node.dirty, node.failed = revision, false
					}
				}
			}
		}
	}
}

func (d *Desktop) treeDisplayed(pane *browser) bool {
	return d.treeFrame != 0 && pane.tree.rendered == d.treeFrame && d.isCurrentPane(pane) && pane.watchesTree()
}

func (d *Desktop) requestVisibleTreeWork(pane *browser) {
	if !d.treeDisplayed(pane) || d.window == nil {
		return
	}
	tree := &pane.tree
	demand := tree.demand()
	for key := range demand.parents {
		d.requestTreeBranch(pane, key, demand)
	}
	metadata := make(map[library.MountedPathKey][]*treeNode)
	for key := range demand.rows {
		node := tree.nodes[key]
		if node == nil || node.fetching || node.failed || node.ref.ID <= 0 ||
			(node.dirty == 0 && node.entry.RootID != "") {
			continue
		}
		parent := key.Parent()
		if branch := tree.branches[parent]; branch != nil && branch.dirty == 0 && !branch.loading {
			metadata[parent] = append(metadata[parent], node)
		}
	}
	for parent, nodes := range metadata {
		d.requestTreeMetadata(pane, parent, nodes)
	}
}

func (d *Desktop) treeSession(pane *browser) *library.Session {
	session := d.paneSession(pane)
	if session != nil && pane.tree.generation == session.Generation {
		return session
	}
	return nil
}

type branchReadTicket struct {
	parent       library.MountedPathKey
	session      *library.Session
	paneRevision uint64
	revision     int64
}

type branchReadResult struct {
	rows     []library.Reference
	entries  []library.Entry
	totals   library.BrowseTotals
	ancestor library.MountedFolder
	err      error
}

func (d *Desktop) requestTreeBranch(pane *browser, key library.MountedPathKey, demand treeDemand) {
	branch := pane.tree.branches[key]
	if branch == nil || branch.loading || branch.failed || (branch.items != nil && branch.dirty == 0) {
		return
	}
	if key != pane.tree.root && !pane.tree.outline.Open.Has(treeItem{key: key}) {
		return
	}
	session := d.treeSession(pane)
	if session == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	branch.loading = true
	ticket := branchReadTicket{parent: key, session: session, paneRevision: pane.revision, revision: branch.revision}
	hidden := d.pluginUI.settings.values.ShowHidden
	query := library.Query{RootID: key.RootID, Directory: key.Relative, Sort: d.settings.Sort,
		Hidden: hidden, HideDotfiles: !hidden, Search: pane.search, KeepFolders: true}
	pane.fileFilter.apply(&query)
	names := make([]string, 0, len(branch.names)+len(demand.rows))
	for name := range branch.names {
		names = append(names, name)
	}
	for row := range demand.rows {
		if row.Parent() == key {
			names = append(names, path.Base(row.Relative))
		}
	}
	ctx, root := pane.tree.ctx, pane.tree.root
	go func() {
		var result branchReadResult
		result.rows, result.entries, result.totals, result.err = session.BrowseReferences(ctx, query, 0, names...)
		if key == root && errors.Is(result.err, fs.ErrNotExist) {
			result.ancestor = missingTreeAncestor(ctx, session, key, hidden)
		}
		end()
		mygo.RunOnMain(func() {
			d.finishTreeBranch(pane, branch, ticket, result)
		})
	}()
}

func missingTreeAncestor(ctx context.Context, session *library.Session, key library.MountedPathKey, hidden bool) library.MountedFolder {
	for key.Relative != "." {
		key = key.Parent()
		folder, err := session.ResolveBrowseFolder(ctx, key.RootID, key.Relative, hidden)
		if err == nil {
			return folder
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, library.ErrBrowseHiddenFolder) {
			break
		}
	}
	return library.MountedFolder{}
}

func (d *Desktop) treeTicketCurrent(pane *browser, ticket branchReadTicket) bool {
	return !d.closing && pane.hasTreeSnapshot() && pane.revision == ticket.paneRevision &&
		pane.tree.generation == ticket.session.Generation && d.readyWorkspaceSession(pane.workspaceID) == ticket.session
}

func (d *Desktop) treeChangeWaiting(pane *browser, ticket branchReadTicket) bool {
	d.treeChanges.mu.Lock()
	defer d.treeChanges.mu.Unlock()
	batch := d.treeChanges.pending[d.sessions[pane.workspaceID]].batch
	if batch.Empty() || batch.Revision != 0 && batch.Revision <= ticket.revision {
		return false
	}
	for _, change := range batch.Paths {
		if change.Path.Parent() == ticket.parent ||
			change.Path == ticket.parent && change.Fields&library.CatalogMembership != 0 {
			return true
		}
	}
	for _, scope := range batch.LiveScopes {
		if ticket.parent.Within(scope) {
			return true
		}
	}
	for _, scopes := range [][]library.MountedPathKey{batch.FailedScopes, batch.RecoveryScopes} {
		for _, scope := range scopes {
			if ticket.parent.Within(scope) || scope.Within(ticket.parent) {
				return true
			}
		}
	}
	return false
}

func (d *Desktop) finishTreeBranch(pane *browser, branch *treeBranch, ticket branchReadTicket, result branchReadResult) {
	tree := &pane.tree
	valid := func() bool {
		if !d.treeTicketCurrent(pane, ticket) || tree.branches[ticket.parent] != branch {
			return false
		}
		if branch.revision != ticket.revision || d.treeChangeWaiting(pane, ticket) {
			branch.loading = false
			d.requestVisibleTreeWork(pane)
			return false
		}
		return true
	}
	if !valid() {
		return
	}
	apply := func() {
		if !valid() {
			return
		}
		branch.loading = false
		if result.ancestor.RootID != "" {
			if d.treeDisplayed(pane) {
				d.commitPath(pane, result.ancestor, pathRequest{historyIndex: -1})
			}
			return
		}
		if result.err != nil {
			branch.failed = true
			if branch.items == nil {
				tree.invalidateOutline()
			}
			if d.treeDisplayed(pane) && !errors.Is(result.err, context.Canceled) {
				d.report(result.err)
			}
			return
		}
		tree.replaceBranch(ticket.parent, result.rows, result.entries)
		if ticket.parent == tree.root {
			selectedID := int64(0)
			if pane.selected >= 0 && pane.selected < len(pane.rows) {
				selectedID = pane.rows[pane.selected].ID
			}
			if !slices.Equal(pane.rows, result.rows) {
				pane.metadata.reset(nil)
			}
			pane.rows = result.rows
			pane.browseTotals = result.totals
			pane.selected = slices.IndexFunc(pane.rows, func(row library.Reference) bool { return row.ID == selectedID })
			clear(pane.entries)
			for _, item := range tree.branches[tree.root].items {
				if entry := tree.entry(item); entry.RootID != "" {
					pane.entries[entry.ID] = entry
				}
			}
		}
	}
	if d.treeDisplayed(pane) && d.branchAffectsDisplay(pane, ticket.parent, result) {
		d.window.Update(apply)
	} else {
		apply()
	}
}

func (d *Desktop) branchAffectsDisplay(pane *browser, key library.MountedPathKey, result branchReadResult) bool {
	tree := &pane.tree
	demand := tree.demand()
	if _, needed := demand.parents[key]; !needed {
		return false
	}
	if result.err != nil || key == tree.root && pane.browseTotals != result.totals {
		return true
	}
	branch := tree.branches[key]
	if branch.items == nil || len(branch.items) != len(result.rows) {
		return true
	}
	visibleChildren := make(map[library.MountedPathKey]struct{})
	for row := range demand.rows {
		if row == key || !row.Within(key) {
			continue
		}
		for row.Parent() != key {
			row = row.Parent()
		}
		visibleChildren[row] = struct{}{}
	}
	for i, ref := range result.rows {
		item := branch.items[i]
		node := tree.nodes[item.key]
		next := treeItem{key: library.MountedPathKey{RootID: key.RootID, Relative: path.Join(key.Relative, ref.Name)}}
		if node == nil || item != next || node.ref.Directory != ref.Directory {
			if _, visible := visibleChildren[item.key]; visible ||
				tree.outline.Open.Has(item) || tree.outline.Open.Has(next) {
				return true
			}
			continue
		}
		if _, visible := demand.rows[item.key]; visible && node.ref != ref {
			return true
		}
	}
	for _, entry := range result.entries {
		k := library.MountedPathKey{RootID: key.RootID, Relative: path.Join(key.Relative, entry.Name)}
		if _, visible := demand.rows[k]; visible && !sameTreeEntry(tree.entry(treeItem{key: k}), entry) {
			return true
		}
	}
	return false
}

func sameTreeEntry(a, b library.Entry) bool {
	left, right := a.Folder, b.Folder
	a.Folder, b.Folder = nil, nil
	return a == b && (left == right || left != nil && right != nil && *left == *right)
}

type treeMetadataRead struct {
	node  *treeNode
	key   library.MountedPathKey
	ref   library.Reference
	dirty int64
}

func (d *Desktop) requestTreeMetadata(pane *browser, parent library.MountedPathKey, nodes []*treeNode) {
	session := d.treeSession(pane)
	if session == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	ctx := pane.tree.ctx
	ticket := branchReadTicket{parent: parent, session: session, paneRevision: pane.revision, revision: pane.tree.branches[parent].revision}
	reads := make([]treeMetadataRead, 0, min(len(nodes), metadataPage))
	refs := make([]library.Reference, 0, cap(reads))
	for _, node := range nodes[:min(len(nodes), metadataPage)] {
		node.fetching = true
		key := library.MountedPathKey{RootID: parent.RootID, Relative: path.Join(parent.Relative, node.ref.Name)}
		reads = append(reads, treeMetadataRead{node: node, key: key, ref: node.ref, dirty: node.dirty})
		refs = append(refs, node.ref)
	}
	go func() {
		entries, err := session.Catalog.Read(ctx, refs)
		end()
		mygo.RunOnMain(func() {
			d.finishTreeMetadata(pane, ticket, reads, entries, err)
		})
	}()
}

func (d *Desktop) finishTreeMetadata(pane *browser, ticket branchReadTicket, reads []treeMetadataRead, entries []library.Entry, err error) {
	if !d.treeTicketCurrent(pane, ticket) {
		return
	}
	tree := &pane.tree
	install := func() {
		if !d.treeTicketCurrent(pane, ticket) {
			return
		}
		branch := tree.branches[ticket.parent]
		waiting := branch == nil || branch.revision != ticket.revision || d.treeChangeWaiting(pane, ticket)
		for _, read := range reads {
			node := tree.nodes[read.key]
			if node != read.node {
				continue
			}
			node.fetching = false
			if waiting || node.ref != read.ref || node.dirty != read.dirty {
				continue
			}
			index := slices.IndexFunc(entries, func(entry library.Entry) bool { return entry.ID == read.ref.ID })
			if err != nil || index < 0 {
				node.failed = true
				continue
			}
			node.entry, node.dirty = entries[index], 0
			if ticket.parent == tree.root {
				pane.entries[node.entry.ID] = node.entry
			}
		}
		d.requestVisibleTreeWork(pane)
	}
	demand := tree.demand()
	if d.treeDisplayed(pane) && !d.treeChangeWaiting(pane, ticket) &&
		slices.ContainsFunc(reads, func(read treeMetadataRead) bool {
			_, visible := demand.rows[read.key]
			return visible
		}) {
		d.window.Update(install)
	} else {
		install()
	}
}

func (d *Desktop) submitTreeEntry(pane *browser, item treeItem) {
	if entry, ok := pane.tree.actionEntry(item); ok {
		if entry.RootID != "" {
			d.submitFileEntry(pane, entry)
			return
		}
		// The initial outline only carries references for some rows.
		session := d.treeSession(pane)
		if session == nil || entry.ID <= 0 {
			return
		}
		end, err := session.BeginWork()
		if err != nil {
			return
		}
		ctx := pane.tree.ctx
		ticket := branchReadTicket{parent: item.key.Parent(), session: session, paneRevision: pane.revision}
		go func() {
			resolved, err := session.Catalog.Find(ctx, entry.ID)
			end()
			d.window.Update(func() {
				current, ok := pane.tree.actionEntry(item)
				if !d.treeTicketCurrent(pane, ticket) || !d.treeDisplayed(pane) || !ok ||
					current.ID != entry.ID || d.treeChangeWaiting(pane, ticket) {
					return
				}
				if err != nil {
					d.report(err)
					return
				}
				pane.tree.nodes[item.key].entry = resolved
				d.submitFileEntry(pane, resolved)
			})
		}()
	}
}
