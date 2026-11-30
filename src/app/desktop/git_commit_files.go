package desktop

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const gitCommitFilesTree = 1

type gitCommitFileKey struct {
	path      string
	directory bool
}

type gitCommitFilesView struct {
	mode                   int
	truncated              bool
	commit                 string
	loading, ready         bool
	problem                string
	changes                []sdk.Change
	roots                  []gitCommitFileKey
	children               map[gitCommitFileKey][]gitCommitFileKey
	records                map[gitCommitFileKey]sdk.Change
	list                   ui.ListState
	tree                   ui.OutlineState[gitCommitFileKey]
	listCursor, treeCursor int
	reveal, fileVisible    bool
}

func (v *gitCommitFilesView) setCommit(oid string) {
	if v.commit != oid {
		*v = gitCommitFilesView{mode: v.mode, commit: oid, listCursor: -1, treeCursor: -1}
	}
}

func (v *gitCommitFilesView) begin(oid string) {
	v.setCommit(oid)
	if oid != "" {
		v.loading, v.problem = !v.ready, ""
	}
}

func (v *gitCommitFilesView) fail(oid string, err error) {
	if oid != "" && oid == v.commit {
		v.loading, v.problem = false, err.Error()
	}
}

func (v *gitCommitFilesView) publish(oid string, changes []sdk.Change) {
	if oid == "" || oid != v.commit {
		return
	}
	v.loading, v.ready, v.problem = false, true, ""
	if slices.Equal(v.changes, changes) {
		return
	}
	v.changes = changes
	v.records = make(map[gitCommitFileKey]sdk.Change, len(changes))
	v.children = make(map[gitCommitFileKey][]gitCommitFileKey)
	known := make(map[gitCommitFileKey]bool)
	var root gitCommitFileKey
	for _, change := range changes {
		key := gitCommitFileKey{path: change.Path}
		v.records[key] = change
		for !known[key] {
			known[key] = true
			parent := gitCommitFileKey{}
			if !v.legacyCaption(key) {
				if dir := path.Dir(key.path); dir != "." && dir != "/" {
					parent = gitCommitFileKey{path: dir, directory: true}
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
		slices.SortFunc(rows, func(a, b gitCommitFileKey) int {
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

func (v *gitCommitFilesView) setMode(file string) {
	v.reveal = file != ""
	if v.mode == gitCommitFilesTree && v.reveal && !v.legacyCaption(gitCommitFileKey{path: file}) {
		for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
			v.tree.Open.Add(gitCommitFileKey{path: dir, directory: true})
		}
	}
}

func (d *Desktop) gitCommitFilesPane(c *ui.Context, headerHeight float32) {
	view := &d.git.commitFiles
	ui.Row(c.Key("git-commit-files-header")).FillWidth().MinHeight(28).Shrink(0).AlignItems(ui.Center).Padding(0, 6).Gap(4).Children(func() {
		ui.Text(c, gitLabel(c, "commit_files")).SingleLine().MinWidth(0).Grow(1).TextColor(c.Theme().TextMuted)
		colors := paletteColors(c)
		labels := [...]string{gitLabel(c, "commit_files_list"), gitLabel(c, "commit_files_tree")}
		tabs := ui.TabsBase(c.Key("git-commit-file-mode"), &view.mode, len(labels))
		tabs.List.Gap(2).Shrink(0).Label(gitLabel(c, "commit_files")).Children(func() {
			for i, label := range labels {
				tab := tabs.Tab(i).Height(26).Padding(0, 8).Center().Radius(4).Label(label)
				if i == view.mode {
					tab.Background(colors.selected)
				} else if tab.Hovered() {
					tab.Background(colors.hover)
				}
				tab.Children(func() {
					ui.Text(c, label).SingleLine().Role(ui.RoleNone).PassThrough()
				})
			}
		}).OnChange(func() { view.setMode(d.git.file) })
	})
	message := ""
	switch {
	case view.problem != "":
		message = gitError(c, view.problem, false)
	case view.loading:
		message = gitLabel(c, "commit_files_loading")
	case view.truncated:
		message = gitLabel(c, "paths_truncated")
	case view.ready && len(view.changes) == 0:
		message = gitLabel(c, "commit_files_empty")
	}
	if message != "" {
		ui.Text(c, message).SingleLine().Padding(2, 8).Tooltip(message).TextColor(c.Theme().TextMuted)
	}
	if len(view.changes) == 0 {
		return
	}
	workspaceTableFrame(c, headerHeight).FillWidth().Grow(1).Children(func() {
		columns := []ui.TableColumn{
			{Title: gitLabel(c, "path"), ID: "path", MinWidth: 80},
			{Title: gitLabel(c, "state"), ID: "state", Width: 92},
		}
		if view.mode == gitCommitFilesTree {
			d.gitCommitTree(c, columns)
		} else {
			d.gitCommitList(c, columns)
		}
	})
}

func (d *Desktop) chooseGitCommitFile(change sdk.Change) {
	if change.Path != "" && change.Path != d.git.file {
		d.loadGitDiff(change)
	}
}

func (d *Desktop) gitCommitList(c *ui.Context, columns []ui.TableColumn) {
	view := &d.git.commitFiles
	state := &view.list
	state.Selected = &view.listCursor
	state.RowHeight = max(29, c.Theme().FontSize+12)
	state.Key = func(row int) any { return view.changes[row].Path }
	if view.reveal {
		if i := slices.IndexFunc(view.changes, func(change sdk.Change) bool { return change.Path == d.git.file }); i >= 0 {
			state.Choose(i)
			state.ScrollIntoView(i)
		}
		view.reveal = false
	}
	ui.Table(c.Key("git-commit-files-list"), state, columns, len(view.changes), func(row, col int) {
		change := view.changes[row]
		label := change.Path
		if change.PreviousPath != "" {
			label = change.PreviousPath + " → " + change.Path
		}
		d.gitCommitFileCell(c, change, label, false, col)
	}).FillWidth().Grow(1).MinHeight(0).OnChange(func() {
		if i := view.listCursor; i >= 0 && i < len(view.changes) {
			d.chooseGitCommitFile(view.changes[i])
		}
	})
}

func (d *Desktop) gitCommitTree(c *ui.Context, columns []ui.TableColumn) {
	view := &d.git.commitFiles
	state := &view.tree
	state.List.Selected = &view.treeCursor
	state.List.RowHeight = max(29, c.Theme().FontSize+12)
	state.List.Label = func(row int) string { return view.fileName(state.Item(row)) }
	state.Prefix = func(row ui.OutlineRow) {
		width := state.List.Columns.Widths[columns[0].ID]
		if width <= 0 {
			width = d.git.split - columns[1].Width - 24
		}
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
	ui.OutlineTable(c.Key("git-commit-files-tree"), state, columns, view.roots,
		func(key gitCommitFileKey) []gitCommitFileKey { return view.children[key] }, func(key gitCommitFileKey, col int) {
			change := view.records[key]
			if key.directory {
				change.Path = key.path
			}
			d.gitCommitFileCell(c, change, view.fileName(key), key.directory, col)
		}).FillWidth().Grow(1).MinHeight(0).OnChange(func() {
		if i := view.treeCursor; i >= 0 && i < state.Rows() {
			d.chooseGitCommitFile(view.records[state.Item(i)])
		}
	})
	state.Prefix = nil
	row := -1
	if d.git.file != "" {
		key := gitCommitFileKey{path: d.git.file}
		for i := range state.Rows() {
			if state.Item(i) == key {
				row = i
				break
			}
		}
	}
	if row >= 0 && (view.reveal || !view.fileVisible) {
		if view.treeCursor != row {
			state.List.Choose(row)
		}
		state.List.ScrollIntoView(row)
		c.AnimationFrame()
	}
	view.fileVisible, view.reveal = row >= 0, false
}

func (v *gitCommitFilesView) legacyCaption(key gitCommitFileKey) bool {
	return !key.directory && v.records[key].Status == "Changed" && strings.Contains(key.path, " => ")
}

func (v *gitCommitFilesView) fileName(key gitCommitFileKey) string {
	if v.legacyCaption(key) {
		return key.path
	}
	return path.Base(key.path)
}

func (d *Desktop) gitCommitFileCell(c *ui.Context, change sdk.Change, label string, directory bool, col int) {
	if col == 0 {
		icon := "file"
		if directory {
			icon = "folder"
		}
		ui.Row(c).FillHeight().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
			d.applicationIcon(c, icon, 14)
			ui.Text(c, label).SingleLine().MinWidth(0).Tooltip(change.Path)
		})
	} else if !directory {
		ui.Text(c, gitChangeLabel(c, change.Status)).SingleLine().TextColor(c.Theme().TextMuted)
	}
}

func gitChangeLabel(c *ui.Context, status string) string {
	label := gitLabel(c, "state."+strings.ToLower(status))
	if strings.HasPrefix(label, "gasset.git.state.") {
		return status
	}
	return label
}
