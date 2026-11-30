package desktop

import (
	"context"
	"path"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type treeItem struct {
	key     library.MountedPathKey
	loading bool
}

type treeNode struct {
	ref      library.Reference
	entry    library.Entry
	dirty    int64
	fetching bool
	failed   bool
}

type treeBranch struct {
	items    []treeItem
	names    map[string]struct{}
	revision int64
	dirty    int64
	loading  bool
	open     bool
	failed   bool
}

type treePosition struct {
	selected        treeItem
	top, next, prev treeItem
	first           int
}

type outlineState struct {
	outline    ui.OutlineState[treeItem]
	root       library.MountedPathKey
	branches   map[library.MountedPathKey]*treeBranch
	nodes      map[library.MountedPathKey]*treeNode
	selected   int
	position   *treePosition
	rendered   uint64
	generation string
	cancel     context.CancelFunc
	ctx        context.Context
}

func treeRoot(pane *browser) library.MountedPathKey {
	return library.MountedPathKey{RootID: pane.place.RootID, Relative: path.Clean(pane.place.Directory)}
}

func (p *browser) watchesTree() bool {
	return p.place.Mode == "Tree" && p.place.RootID != "" && !p.allRoots && p.kind == ""
}

func (p *browser) hasTreeSnapshot() bool {
	return p.tree.generation != "" && p.tree.root == treeRoot(p)
}

func (p *browser) treeNeedsBootstrap() bool {
	return p.watchesTree() && !p.hasTreeSnapshot() && p.filesDirty && p.cancel == nil
}

func (t *outlineState) reset(root library.MountedPathKey, rows []library.Reference, entries []library.Entry) {
	t.stop()
	t.outline.Generation++
	if t.root != root {
		t.outline.Open.Clear()
	}
	t.root = root
	t.branches = make(map[library.MountedPathKey]*treeBranch)
	t.nodes = make(map[library.MountedPathKey]*treeNode, len(rows))
	t.position = nil
	t.selected = -1
	t.replaceBranch(root, rows, entries)
	t.position = nil
}

func (t *outlineState) stop() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
		t.ctx = nil
	}
	t.generation = ""
}

func (t *outlineState) branch(key library.MountedPathKey) *treeBranch {
	b := t.branches[key]
	if b == nil {
		b = &treeBranch{}
		t.branches[key] = b
	}
	return b
}

func (t *outlineState) itemAt(i int) treeItem {
	if i >= 0 && i < t.outline.Rows() {
		return t.outline.Item(i)
	}
	return treeItem{}
}

func (t *outlineState) entry(item treeItem) library.Entry {
	node := t.nodes[item.key]
	if node == nil {
		return library.Entry{}
	}
	if node.entry.RootID != "" {
		return node.entry
	}
	return library.Entry{ID: node.ref.ID, Name: node.ref.Name, Directory: node.ref.Directory, Size: node.ref.Size}
}

func (t *outlineState) actionEntry(item treeItem) (library.Entry, bool) {
	node := t.nodes[item.key]
	if node == nil || item.loading || node.dirty != 0 ||
		(t.branches[item.key.Parent()] != nil && t.branches[item.key.Parent()].dirty != 0) {
		return library.Entry{}, false
	}
	return t.entry(item), true
}

func (t *outlineState) selectedEntry() (library.Entry, bool) {
	entry, ok := t.actionEntry(t.itemAt(t.selected))
	return entry, ok && entry.RootID != ""
}

func (t *outlineState) invalidateOutline() {
	if t.position == nil && t.outline.Rows() != 0 {
		first, _ := t.outline.List.Visible()
		t.position = &treePosition{
			selected: t.itemAt(t.selected), first: first,
			top: t.itemAt(first), next: t.itemAt(first + 1), prev: t.itemAt(first - 1),
		}
	}
	t.outline.Generation++
}

func (t *outlineState) restorePosition() bool {
	saved := t.position
	if saved == nil {
		return false
	}
	t.position = nil
	changed := false
	if saved.selected != (treeItem{}) && t.itemAt(t.selected) != saved.selected {
		index := t.index(saved.selected)
		if index != t.selected {
			t.outline.List.Choose(index)
			changed = true
		}
	}
	if saved.top == (treeItem{}) || t.itemAt(saved.first) == saved.top {
		return changed
	}
	top := t.index(saved.top)
	// MyGo retains the pixel offset of keys within its bounded lookup.
	if top >= 0 && top >= saved.first-1000 && top <= saved.first+1000 {
		return changed
	}
	if top < 0 {
		top = t.index(saved.next)
	}
	if top < 0 {
		top = t.index(saved.prev)
	}
	if top < 0 {
		top = min(saved.first, t.outline.Rows()-1)
	}
	if top >= 0 {
		t.outline.List.ScrollTo(top, ui.Start)
		return true
	}
	return changed
}

func (t *outlineState) index(item treeItem) int {
	if item != (treeItem{}) {
		for row := range t.outline.Rows() {
			if t.outline.Item(row) == item {
				return row
			}
		}
	}
	return -1
}

func (t *outlineState) replaceBranch(key library.MountedPathKey, rows []library.Reference, entries []library.Entry) {
	branch := t.branch(key)
	metadata := make(map[int64]library.Entry, len(entries))
	for _, entry := range entries {
		metadata[entry.ID] = entry
	}
	items := make([]treeItem, 0, len(rows))
	removed := make(map[library.MountedPathKey]struct{}, len(branch.items))
	for _, item := range branch.items {
		removed[item.key] = struct{}{}
	}
	shapeChanged := branch.items == nil
	for _, ref := range rows {
		key := library.MountedPathKey{RootID: key.RootID, Relative: path.Join(key.Relative, ref.Name)}
		item := treeItem{key: key}
		items = append(items, item)
		delete(removed, key)
		node := t.nodes[key]
		if node == nil {
			node = &treeNode{}
			t.nodes[key] = node
		} else if node.ref.Directory != ref.Directory {
			shapeChanged = true
			t.pruneBranch(key)
		}
		if node.ref.ID != ref.ID {
			node.entry = library.Entry{}
			node.failed = false
		}
		node.ref = ref
		if entry, found := metadata[ref.ID]; found {
			node.entry, node.dirty, node.failed = entry, 0, false
		}
	}
	for key := range removed {
		t.pruneBranch(key)
		delete(t.nodes, key)
	}
	if shapeChanged || !slices.Equal(branch.items, items) {
		t.invalidateOutline()
	}
	branch.items = items
	branch.names = nil
	branch.dirty, branch.loading, branch.failed = 0, false, false
}

func (t *outlineState) pruneBranch(key library.MountedPathKey) {
	t.outline.Open.Remove(treeItem{key: key})
	if b := t.branches[key]; b != nil {
		delete(t.branches, key)
		for _, child := range b.items {
			t.pruneBranch(child.key)
			delete(t.nodes, child.key)
		}
	}
}

type treeDemand struct {
	rows    map[library.MountedPathKey]struct{}
	parents map[library.MountedPathKey]struct{}
}

func (t *outlineState) demand() treeDemand {
	demand := treeDemand{
		rows:    make(map[library.MountedPathKey]struct{}),
		parents: map[library.MountedPathKey]struct{}{t.root: {}},
	}
	add := func(item treeItem, inView bool) {
		if item == (treeItem{}) {
			return
		}
		if !item.loading {
			demand.rows[item.key] = struct{}{}
		}
		if !inView {
			return
		}
		if item.loading || t.outline.Open.Has(item) {
			demand.parents[item.key] = struct{}{}
		}
		for key := item.key.Parent(); key.Within(t.root); key = key.Parent() {
			demand.parents[key] = struct{}{}
			if key == t.root {
				break
			}
		}
	}
	first, last := t.outline.List.Visible()
	for row := max(0, first); row <= last && row < t.outline.Rows(); row++ {
		add(t.outline.Item(row), true)
	}
	add(t.itemAt(t.selected), false)
	return demand
}
