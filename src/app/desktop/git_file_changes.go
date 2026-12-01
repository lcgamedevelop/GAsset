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
	lists         [2]ui.ListState
	cursors       [2]int
	stagedProblem string
	indexNotice   string
	indexProblem  string
	truncated     bool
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
				d.gitChangeSection(c, headerHeight, false, compactRows)
				d.gitChangeSection(c, headerHeight, true, compactRows)
			}
			if d.git.canCommit() {
				d.gitCommitForm(c, compact)
			}
		})
	})
}

func (d *Desktop) gitChangeSection(c *ui.Context, headerHeight float32, staged, compact bool) {
	section, index := "unstaged", 0
	if staged {
		section, index = "staged", 1
	}
	view := &d.git.fileChanges
	state := &view.lists[index]
	state.Selected = &view.cursors[index]
	items := make([]sdk.Change, 0)
	for _, change := range d.git.changes {
		if change.Staged == staged && change.Path != "" {
			items = append(items, change)
		}
	}
	selected := -1
	if d.git.staged == staged {
		selected = slices.IndexFunc(items, func(change sdk.Change) bool { return change.Path == d.git.file })
	}
	if selected != view.cursors[index] {
		state.Choose(selected)
	}
	state.Key = func(row int) any { return items[row].Path }
	state.RowHeight = max(29, c.Theme().FontSize+12)
	colors := paletteColors(c)
	stageDisabled := d.git.busy || d.git.write.open || d.git.write.pending
	onChange := func() {
		i := view.cursors[index]
		if i >= 0 && i < len(items) && !d.git.write.running {
			file := items[i]
			if file.Path != d.git.file || file.Staged != d.git.staged {
				d.git.selected = slices.Index(d.git.changes, file)
				d.loadGitDiff(file)
			}
		}
	}
	heading := gitLabel(c, section)
	workspaceFrame(c, ui.Column(c.Key("git-change-section-"+section))).FillWidth().Grow(1).
		Children(func() {
			if !compact || len(items) == 0 {
				ui.Text(c, heading).FillWidth().Height(24).Shrink(0).Padding(2, 8).
					SingleLine().Background(colors.raised).TextColor(colors.muted)
			}
			if staged && view.stagedProblem != "" {
				message := gitError(c, view.stagedProblem, false)
				ui.Text(c, message).SingleLine().Padding(2, 8).Tooltip(message)
			}
			if len(items) == 0 {
				return
			}
			if compact {
				state.RowHeight = max(29, c.Theme().FontSize+8)
				ui.List(c.Key("git-file-rows-compact"), state, len(items), func(row int) {
					change := items[row]
					ui.Row(c).Fill().AlignItems(ui.Center).Padding(0, 4).Gap(5).Children(func() {
						if row == 0 {
							ui.Text(c, heading).SingleLine().Shrink(0).TextColor(colors.muted)
						}
						ui.Text(c, change.Path).SingleLine().MinWidth(0).Grow(1).Tooltip(change.Path)
						d.gitStageButton(c, change, stageDisabled, true)
					})
				}).FillWidth().Grow(1).MinHeight(0).Label(heading).OnChange(onChange)
				return
			}
			columns := []ui.TableColumn{
				{Title: gitLabel(c, "path"), ID: "path", MinWidth: 70},
				{Title: gitLabel(c, "state"), ID: "state", Width: 85},
				{ID: "stage", Width: 108, Fixed: true},
			}
			theme := *c.Theme()
			theme.Spacing = headerHeight / 8
			theme.Border, theme.Accent, theme.InactiveAccent, theme.AccentText = colors.divider, colors.selected, colors.selected, colors.text
			ui.Themed(c, &theme).FillWidth().Grow(1).MinHeight(0).Children(func() {
				ui.Table(c.Key("git-file-rows-"+section), state, columns, len(items), func(row, col int) {
					change := items[row]
					if col < 2 {
						d.gitCommitFileCell(c, change, change.Path, false, col)
					} else {
						ui.Row(c).Fill().Center().Children(func() {
							d.gitStageButton(c, change, stageDisabled, true)
						})
					}
				}).FillWidth().Grow(1).MinHeight(0).OnChange(onChange)
			})
		})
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
