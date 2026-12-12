package desktop

import (
	"context"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitFileChangesView struct {
	indexPath     string
	indexStaged   bool
	mode          int
	sections      [2]gitChangeSectionState
	stagedProblem string
	indexNotice   string
	indexProblem  string
	truncated     bool
}

type gitChangeSectionState struct {
	gitFileTree
	list         ui.ListState
	listCursor   int
	selectedPath string
	reveal       bool
}

func (v *gitChangeSectionState) selectPath(file string) {
	if v.selectedPath == file {
		return
	}
	v.selectedPath = file
	v.reveal = file != ""
	if file == "" {
		v.tree.List.Choose(-1)
		v.fileVisible = false
	}
}

const gitStatusLimit = 500

func readGitFileStatus(ctx context.Context, client gitproject.Client, id string, canWrite bool) (sdk.RepositoryStatus, string, error) {
	status, err := client.Status(ctx, id, "")
	if err != nil {
		return status, "", err
	}
	status, problem := completeGitFileStatus(ctx, client, id, status, canWrite)
	return status, problem, nil
}

func completeGitFileStatus(ctx context.Context, client gitproject.Client, id string, status sdk.RepositoryStatus, canWrite bool) (sdk.RepositoryStatus, string) {
	if client.Backend == gitproject.SVN || !canWrite || !status.Truncated && len(status.Changes) < gitStatusLimit {
		return status, ""
	}
	review, err := client.PrepareCommit(ctx, id)
	if err != nil {
		return status, err.Error()
	}
	if review.Branch != status.Branch && !(review.Branch == "" && status.Branch == "HEAD") {
		return status, string(sdk.GitVersionConflict)
	}
	status.Changes = slices.DeleteFunc(status.Changes, func(change sdk.Change) bool { return change.Staged })
	status.Changes = append(status.Changes, review.Files...)
	return status, ""
}

func hasGitStagedChanges(changes []sdk.Change) bool {
	return slices.ContainsFunc(changes, func(change sdk.Change) bool { return change.Staged && change.Path != "" })
}

func (d *Desktop) publishGitFileStatus(status sdk.RepositoryStatus, stagedProblem string) {
	d.git.branch, d.git.changes = status.Branch, status.Changes
	d.git.fileChanges.stagedProblem = stagedProblem
	d.git.fileChanges.truncated = status.Truncated
	d.git.fileChanges.indexNotice, d.git.fileChanges.indexProblem, d.git.fileChanges.indexPath = "", "", ""
	d.git.publishSVNStatus(status)
}

func (d *Desktop) gitFileChangesPane(c *ui.Context, headerHeight float32, compact, scroll bool) {
	container := ui.Column(c.Key("git-file-changes")).Fill()
	if scroll {
		container = ui.Scroll(c.Key("git-file-changes-scroll")).Fill().MinHeight(0)
	}
	container.Children(func() {
		content := ui.Column(c.Key("git-file-changes-content")).FillWidth().Grow(1).MinHeight(0).Gap(4)
		if scroll {
			content.MinHeight(270).Shrink(0)
		}
		content.Children(func() {
			if problem := d.git.fileChanges.indexProblem; problem != "" {
				ui.Text(c, gitLabel(c, d.git.fileChanges.indexNotice)).SingleLine().Padding(2, 6)
				text := gitLabel(c, "status_read_failed") + " " + gitError(c, problem, false)
				ui.Text(c, text).SingleLine().MinWidth(0).Padding(2, 6).Tooltip(text)
			} else if d.git.fileChanges.truncated {
				ui.Text(c, gitLabel(c, "paths_truncated")).SingleLine().MinWidth(0).Padding(2, 6)
			}
			compactRows := compact || d.git.split > 0 && d.git.split < 285
			if d.git.isSVN() {
				d.svnChangeSection(c, headerHeight)
				d.gitWriteStatus(c)
			} else {
				if !compact {
					ui.Row(c.Key("git-file-mode-header")).FillWidth().MinHeight(28).Shrink(0).
						AlignItems(ui.Center).Justify(ui.End).Padding(0, 6).Children(func() {
						d.gitWorktreeModeTabs(c)
					})
				}
				d.gitChangeSection(c, headerHeight, false, compactRows)
				d.gitChangeSection(c, headerHeight, true, compactRows)
			}
			if d.git.canCommit() {
				d.gitCommitForm(c, compact)
			}
		})
	})
}

func (d *Desktop) gitWorktreeModeTabs(c *ui.Context) {
	view := &d.git.fileChanges
	gitFileModeTabs(c.Key("git-file-mode"), gitLabel(c, "changes"), &view.mode, func() {
		for i := range view.sections {
			view.sections[i].reveal = true
		}
	})
}

func (d *Desktop) gitChangeSection(c *ui.Context, headerHeight float32, staged, compact bool) {
	section, index := "unstaged", 0
	if staged {
		section, index = "staged", 1
	}
	changes := &d.git.fileChanges
	view := &changes.sections[index]
	tree := changes.mode == gitFileModeTree
	items := make([]sdk.Change, 0)
	for _, change := range d.git.changes {
		if change.Staged == staged && change.Path != "" {
			items = append(items, change)
		}
	}
	file := ""
	if d.git.staged == staged {
		file = d.git.file
	}
	view.selectPath(file)
	if tree {
		view.setChanges(items)
	}
	colors := paletteColors(c)
	stageDisabled := d.git.busy || d.git.write.open || d.git.write.pending
	selectChange := func(change sdk.Change) {
		if !d.git.write.running && (change.Path != d.git.file || change.Staged != d.git.staged) {
			d.git.selected = gitChangeIndex(d.git.changes, change.Path, change.Staged)
			d.loadGitDiff(change)
		}
	}
	heading := gitLabel(c, section)
	workspaceFrame(c, ui.Column(c.Key("git-change-section-"+section))).FillWidth().Grow(1).
		Children(func() {
			if !compact || tree || len(items) == 0 {
				ui.Text(c, heading).FillWidth().Height(24).Shrink(0).Padding(2, 8).
					SingleLine().Background(colors.raised).TextColor(colors.muted)
			}
			if staged && changes.stagedProblem != "" {
				message := gitError(c, changes.stagedProblem, false)
				ui.Text(c, message).SingleLine().Padding(2, 8).Tooltip(message)
			}
			if len(items) == 0 {
				return
			}
			columns := []ui.TableColumn{
				{Title: gitLabel(c, "path"), ID: "path", MinWidth: 70},
				{Title: gitLabel(c, "state"), ID: "state", Width: 85},
				{ID: "stage", Width: 108, Fixed: true},
			}
			rows := func() {
				if tree {
					d.gitChangeTree(c.Key("git-file-tree-"+section), view, heading, columns, compact, stageDisabled, selectChange)
				} else {
					d.gitChangeList(c.Key("git-file-rows-"+section), view, items, heading, columns, compact, stageDisabled, selectChange)
				}
			}
			if compact {
				rows()
				return
			}
			theme := *c.Theme()
			theme.Spacing = headerHeight / 8
			theme.Border, theme.Accent, theme.InactiveAccent, theme.AccentText = colors.divider, colors.selected, colors.selected, colors.text
			ui.Themed(c, &theme).FillWidth().Grow(1).MinHeight(0).Children(rows)
		})
}

func (d *Desktop) gitChangeList(c *ui.Context, view *gitChangeSectionState, items []sdk.Change, heading string, columns []ui.TableColumn, compact, stageDisabled bool, selectChange func(sdk.Change)) {
	state := &view.list
	state.Selected = &view.listCursor
	state.Key = func(row int) any { return items[row].Path }
	selected := slices.IndexFunc(items, func(change sdk.Change) bool { return change.Path == view.selectedPath })
	if selected != view.listCursor {
		state.Choose(selected)
	}
	if view.reveal && selected >= 0 {
		state.ScrollIntoView(selected)
	}
	view.reveal = false
	onChange := func() {
		if i := view.listCursor; i >= 0 && i < len(items) {
			selectChange(items[i])
		}
	}
	if compact {
		state.RowHeight = max(29, c.Theme().FontSize+8)
		ui.List(c, state, len(items), func(row int) {
			change := items[row]
			ui.Row(c).Fill().AlignItems(ui.Center).Padding(0, 4).Gap(5).Children(func() {
				if row == 0 {
					ui.Text(c, heading).SingleLine().Shrink(0).TextColor(c.Theme().TextMuted)
				}
				ui.Text(c, change.Path).NoWrap().MaxLines(1).MinWidth(0).Grow(1).
					Tooltip(change.Path + "\n" + gitChangeLabel(c, change.Status))
				d.gitStageButton(c, change, stageDisabled, true)
			})
		}).FillWidth().Grow(1).MinHeight(0).Label(heading).OnChange(onChange)
		return
	}
	state.RowHeight = max(29, c.Theme().FontSize+12)
	ui.Table(c, state, columns, len(items), func(row, col int) {
		change := items[row]
		d.gitChangeCell(c, change, change.Path, false, col, stageDisabled)
	}).FillWidth().Grow(1).MinHeight(0).Label(heading).OnChange(onChange)
}

func (d *Desktop) gitChangeTree(c *ui.Context, view *gitChangeSectionState, heading string, columns []ui.TableColumn, compact, stageDisabled bool, selectChange func(sdk.Change)) {
	state := view.bindTree()
	state.List.RowHeight = max(29, c.Theme().FontSize+12)
	state.List.Label = func(row int) string { return view.fileName(state.Item(row)) }
	if view.reveal {
		view.revealPath(view.selectedPath)
	}
	state.Prefix = func(row ui.OutlineRow) {
		width := d.git.split - columns[1].Width - columns[2].Width - 24
		if compact {
			width = d.git.split - 94
		} else if measured := state.List.Columns.Widths[columns[0].ID]; measured > 0 {
			width = measured
		}
		d.gitFileTreePrefix(c, width, row)
	}
	children := func(key gitFileKey) []gitFileKey { return view.children[key] }
	var outline ui.Element
	if compact {
		state.List.RowHeight = max(29, c.Theme().FontSize+8)
		outline = ui.Outline(c, state, view.roots, children, func(key gitFileKey) {
			change := view.records[key]
			tooltip := key.path
			if !key.directory {
				tooltip += "\n" + gitChangeLabel(c, change.Status)
			}
			ui.Row(c).FillWidth().MinWidth(0).MinHeight(state.List.RowHeight).Grow(1).
				AlignItems(ui.Center).Padding(0, 4).Gap(5).Children(func() {
				icon := "file"
				if key.directory {
					icon = "folder"
				}
				d.applicationIcon(c, icon, 14)
				ui.Text(c, view.fileName(key)).NoWrap().MaxLines(1).MinWidth(0).Grow(1).Tooltip(tooltip)
				if !key.directory {
					d.gitStageButton(c, change, stageDisabled, true)
				}
			})
		})
	} else {
		outline = ui.OutlineTable(c, state, columns, view.roots, children, func(key gitFileKey, col int) {
			change := view.records[key]
			if key.directory {
				change.Path = key.path
			}
			d.gitChangeCell(c, change, view.fileName(key), key.directory, col, stageDisabled)
		})
	}
	outline.FillWidth().Grow(1).MinHeight(0).Label(heading).OnChange(func() {
		if row := view.treeCursor; row >= 0 && row < state.Rows() {
			if key := state.Item(row); !key.directory {
				selectChange(view.records[key])
			}
		}
	})
	state.Prefix = nil
	view.showSelection(c, view.selectedPath, view.reveal)
	view.reveal = false
}

func (d *Desktop) gitChangeCell(c *ui.Context, change sdk.Change, label string, directory bool, col int, stageDisabled bool) {
	if col < 2 {
		d.gitFileChangeCell(c, change, label, directory, col)
	} else if !directory {
		ui.Row(c).Fill().Center().Children(func() {
			d.gitStageButton(c, change, stageDisabled, true)
		})
	}
}

func (d *Desktop) gitStageButton(c *ui.Context, change sdk.Change, disabled, row bool) {
	key, label := "git-stage-file", "stage_file"
	if change.Staged {
		key, label = "git-unstage-file", "unstage_file"
	}
	title := gitLabel(c, label)
	button := ui.Button(c.Key(key), title).Height(25).Shrink(0).
		Disabled(disabled || d.git.scope.ReadOnly)
	if row {
		name := fmt.Sprintf(gitLabel(c, label+"_named"), change.Path)
		button.Label(name).Tooltip(name)
	}
	button.OnClick(func() { d.setGitStaged(change) })
}

func (d *Desktop) gitCommitForm(c *ui.Context, compact bool) {
	state := &d.git.write
	colors := paletteColors(c)
	ui.Column(c.Key("git-inline-commit")).FillWidth().Shrink(0).Gap(4).Padding(5, 7).
		BorderWidth(1, 0, 0, 0).BorderColor(colors.divider).Children(func() {
		label := gitLabel(c, "commit_message")
		height := float32(60)
		if compact {
			height = 42
		}
		ui.TextArea(c.Key("git-inline-message"), &state.message).
			FillWidth().Height(height).Label(label).Placeholder(label).
			Disabled(state.running || state.open || state.pending)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			branch := gitCommitTarget(c, d.git.branch)
			if d.git.isSVN() {
				branch = fmt.Sprintf(gitLabel(c, "svn_paths_selected"), len(d.git.svn.selected))
			}
			ui.Text(c, branch).MinWidth(0).Grow(1).SingleLine().Tooltip(branch).TextColor(colors.muted)
			ui.PrimaryButton(c.Key("git-inline-review"), gitLabel(c, "commit_review")).
				Height(28).Shrink(0).Disabled(!d.canReviewGitCommit()).OnClick(d.prepareGitCommit)
		})
	})
}

func gitCommitTarget(c *ui.Context, branch string) string {
	if branch == "" || branch == "HEAD" {
		return gitLabel(c, "commit_detached")
	}
	return fmt.Sprintf(gitLabel(c, "commit_target"), branch)
}
