package desktop

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const gitFileModeTree = 1

type gitFileKey struct {
	path      string
	directory bool
}

type gitFileTree struct {
	changes     []sdk.Change
	roots       []gitFileKey
	children    map[gitFileKey][]gitFileKey
	records     map[gitFileKey]sdk.Change
	tree        ui.OutlineState[gitFileKey]
	treeCursor  int
	fileVisible bool
}

func (v *gitFileTree) setChanges(changes []sdk.Change) {
	if slices.Equal(v.changes, changes) {
		return
	}
	v.changes = changes
	v.records = make(map[gitFileKey]sdk.Change, len(changes))
	v.children = make(map[gitFileKey][]gitFileKey)
	known := make(map[gitFileKey]bool)
	var root gitFileKey
	for _, change := range changes {
		key := gitFileKey{path: change.Path}
		v.records[key] = change
		for !known[key] {
			known[key] = true
			parent := gitFileKey{}
			if !v.legacyCaption(key) {
				if dir := path.Dir(key.path); dir != "." && dir != "/" {
					parent = gitFileKey{path: dir, directory: true}
				}
			}
			v.children[parent] = append(v.children[parent], key)
			if parent == root {
				break
			}
			key = parent
		}
	}
	for _, rows := range v.children {
		slices.SortFunc(rows, func(a, b gitFileKey) int {
			if a.directory != b.directory {
				if a.directory {
					return -1
				}
				return 1
			}
			if byName := cmp.Compare(strings.ToLower(a.path), strings.ToLower(b.path)); byName != 0 {
				return byName
			}
			return cmp.Compare(a.path, b.path)
		})
	}
	v.roots = v.children[root]
	v.tree.Generation++
}

func (v *gitFileTree) revealPath(file string) {
	if file == "" || v.legacyCaption(gitFileKey{path: file}) {
		return
	}
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		v.tree.Open.Add(gitFileKey{path: dir, directory: true})
	}
}

func (v *gitFileTree) bindTree() *ui.OutlineState[gitFileKey] {
	if v.tree.List.Selected == nil {
		v.treeCursor = -1
		v.tree.List.Selected = &v.treeCursor
	}
	return &v.tree
}

func (view *gitFileTree) showSelection(c *ui.Context, file string, reveal bool) {
	state := &view.tree
	row := -1
	if file != "" {
		key := gitFileKey{path: file}
		for i := range state.Rows() {
			if state.Item(i) == key {
				row = i
				break
			}
		}
	}
	if row >= 0 && (reveal || !view.fileVisible) {
		if view.treeCursor != row {
			state.List.Choose(row)
		}
		state.List.ScrollIntoView(row)
		c.AnimationFrame()
	}
	view.fileVisible = row >= 0
}

func (v *gitFileTree) legacyCaption(key gitFileKey) bool {
	return !key.directory && v.records[key].Status == "Changed" && strings.Contains(key.path, " => ")
}

func (v *gitFileTree) fileName(key gitFileKey) string {
	if v.legacyCaption(key) {
		return key.path
	}
	return path.Base(key.path)
}

func gitFileModeTabs(c *ui.Context, label string, mode *int, onChange func()) {
	colors := paletteColors(c)
	labels := [...]string{gitLabel(c, "commit_files_list"), gitLabel(c, "commit_files_tree")}
	tabs := ui.TabsBase(c, mode, len(labels))
	tabs.List.Gap(2).Shrink(0).Label(label).Children(func() {
		for i, label := range labels {
			tab := tabs.Tab(i).Height(26).Padding(0, 8).Center().Radius(4).Label(label)
			if i == *mode {
				tab.Background(colors.selected)
			} else if tab.Hovered() {
				tab.Background(colors.hover)
			}
			tab.Children(func() {
				ui.Text(c, label).SingleLine().Role(ui.RoleNone).PassThrough()
			})
		}
	}).OnChange(onChange)
}

func (d *Desktop) gitFileTreePrefix(c *ui.Context, width float32, row ui.OutlineRow) {
	ui.Box(c).Width(min(16*float32(row.Depth), max(0, width-66))).Shrink(0)
	arrow := row.Arrow().Size(16, 16).Center()
	if row.Branch {
		icon := "right"
		if row.Open {
			icon = "down"
		}
		arrow.Children(func() { d.applicationIcon(c, icon, 12).PassThrough() })
	}
}
