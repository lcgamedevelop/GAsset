package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitCommitFilesView struct {
	gitFileTree
	mode           int
	truncated      bool
	commit         string
	loading, ready bool
	problem        string
	list           ui.ListState
	listCursor     int
	reveal         bool
}

func (v *gitCommitFilesView) setCommit(oid string) {
	if v.commit != oid {
		*v = gitCommitFilesView{mode: v.mode, commit: oid, listCursor: -1}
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
	v.setChanges(changes)
}

func (v *gitCommitFilesView) setMode(file string) {
	v.reveal = file != ""
	if v.mode == gitFileModeTree {
		v.revealPath(file)
	}
}

func (d *Desktop) gitCommitFilesPane(c *ui.Context, headerHeight float32) {
	view := &d.git.commitFiles
	ui.Row(c.Key("git-commit-files-header")).FillWidth().MinHeight(28).Shrink(0).AlignItems(ui.Center).Padding(0, 6).Gap(4).Children(func() {
		ui.Text(c, gitLabel(c, "commit_files")).SingleLine().MinWidth(0).Grow(1).TextColor(c.Theme().TextMuted)
		gitFileModeTabs(c.Key("git-commit-file-mode"), gitLabel(c, "commit_files"), &view.mode, func() { view.setMode(d.git.file) })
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
		if view.mode == gitFileModeTree {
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
		d.gitFileChangeCell(c, change, label, false, col)
	}).FillWidth().Grow(1).MinHeight(0).OnChange(func() {
		if i := view.listCursor; i >= 0 && i < len(view.changes) {
			d.chooseGitCommitFile(view.changes[i])
		}
	})
}

func (d *Desktop) gitCommitTree(c *ui.Context, columns []ui.TableColumn) {
	view := &d.git.commitFiles
	state := view.bindTree()
	state.List.RowHeight = max(29, c.Theme().FontSize+12)
	state.List.Label = func(row int) string { return view.fileName(state.Item(row)) }
	state.Prefix = func(row ui.OutlineRow) {
		width := state.List.Columns.Widths[columns[0].ID]
		if width <= 0 {
			width = d.git.split - columns[1].Width - 24
		}
		d.gitFileTreePrefix(c, width, row)
	}
	ui.OutlineTable(c.Key("git-commit-files-tree"), state, columns, view.roots,
		func(key gitFileKey) []gitFileKey { return view.children[key] }, func(key gitFileKey, col int) {
			change := view.records[key]
			if key.directory {
				change.Path = key.path
			}
			d.gitFileChangeCell(c, change, view.fileName(key), key.directory, col)
		}).FillWidth().Grow(1).MinHeight(0).OnChange(func() {
		if i := view.treeCursor; i >= 0 && i < state.Rows() {
			d.chooseGitCommitFile(view.records[state.Item(i)])
		}
	})
	state.Prefix = nil
	view.showSelection(c, d.git.file, view.reveal)
	view.reveal = false
}

func (d *Desktop) gitFileChangeCell(c *ui.Context, change sdk.Change, label string, directory bool, col int) {
	if col == 0 {
		icon := "file"
		if directory {
			icon = "folder"
		}
		ui.Row(c).FillHeight().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
			d.applicationIcon(c, icon, 14)
			ui.Text(c, label).NoWrap().MaxLines(1).MinWidth(0).Tooltip(change.Path)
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
