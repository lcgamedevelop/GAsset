package desktop

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitWriteState struct {
	open       bool
	running    bool
	stale      bool
	requestID  string
	message    string
	problem    string
	review     sdk.CommitReview
	outcome    sdk.CommitReceipt
	stagedList ui.ListState
}

func (d *Desktop) setGitStaged(change sdk.Change) {
	if d.git.scope.ReadOnly || d.git.busy || d.git.view != 0 || change.Path == "" {
		return
	}
	id := d.git.repository.ID
	d.git.write.running, d.git.write.problem = true, ""
	d.runGit(30*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		status, err := projects.SetStaged(ctx, id, change.Path, !change.Staged)
		return func() {
			d.git.write.running = false
			if err != nil {
				d.git.write.problem = err.Error()
				d.loadGit()
				return
			}
			d.git.branch, d.git.changes = status.Branch, groupedGitChanges(status.Changes)
			d.git.file, d.git.staged = change.Path, !change.Staged
			d.clearGitDiff()
			d.loadGit()
		}
	})
}

func (d *Desktop) prepareGitCommit() {
	if d.git.scope.ReadOnly || d.git.busy || !d.git.statusReady || d.git.repository.ID == "" {
		return
	}
	id := d.git.repository.ID
	d.git.write.running, d.git.write.problem = true, ""
	d.runGit(15*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		review, err := projects.PrepareCommit(ctx, id)
		return func() {
			d.git.write.running = false
			if err != nil {
				d.git.write.problem = err.Error()
				return
			}
			d.git.write.review, d.git.write.open, d.git.write.stale = review, true, false
			d.git.write.requestID = ""
			d.git.write.stagedList = ui.ListState{}
			if review.HasConflicts {
				d.git.write.problem = "conflict"
			}
		}
	})
}

func (d *Desktop) confirmGitCommit() {
	state := &d.git.write
	if d.git.scope.ReadOnly || !canConfirmGitCommit(state, d.git.busy) {
		return
	}
	id, revision, message := d.git.repository.ID, state.review.Revision, state.message
	if state.requestID == "" {
		state.requestID = rand.Text()
	}
	requestID := state.requestID
	state.running, state.problem = true, ""
	d.runGit(80*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		if err := d.trackGitRequest(projects, id, requestID); err != nil {
			return func() {
				state.running, state.problem = false, err.Error()
			}
		}
		receipt, err := projects.Commit(ctx, requestID, id, revision, message)
		return func() {
			state.running = false
			if err != nil {
				state.problem = err.Error()
				state.stale = state.problem == string(gitproject.ErrVersionConflict) || state.problem == string(sdk.GitStaleOwner)
				return
			}
			state.outcome, state.open = receipt, false
			if receipt.Effects == "committed" {
				state.message = ""
			}
			d.loadGit()
		}
	})
}

func canConfirmGitCommit(state *gitWriteState, busy bool) bool {
	return state.open && !busy && !state.stale && state.review.CanCommit &&
		len(state.message) <= 8192 && strings.TrimSpace(state.message) != "" &&
		!strings.ContainsRune(state.message, 0)
}

func (d *Desktop) reviewStagedGitDiff() {
	id := d.git.repository.ID
	state := &d.git.write
	state.open = false
	d.git.view, d.git.commit, d.git.selected = 0, -1, -1
	d.git.file = ""
	d.clearGitDiff()
	d.runGit(15*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		status, err := projects.Status(ctx, id, "")
		return func() {
			if err != nil {
				state.problem = err.Error()
				return
			}
			d.git.branch, d.git.changes = status.Branch, groupedGitChanges(status.Changes)
			for i, file := range d.git.changes {
				if file.Staged && file.Path != "" {
					d.git.selected = i
					d.loadGitDiff(file)
					return
				}
			}
		}
	})
}

func (d *Desktop) gitWriteStatus(c *ui.Context) {
	state := &d.git.write
	if state.open {
		return
	}
	if effects := state.outcome.Effects; effects != "" {
		oid := state.outcome.CommitOID
		text := gitLabel(c, "outcome."+effects)
		if oid != "" {
			text += " " + oid[:min(10, len(oid))]
		}
		color := c.Theme().TextMuted
		if effects != "committed" {
			color = c.Theme().Danger
		}
		ui.Text(c, text).Wrap().TextColor(color).Padding(0, 8)
		if detail := state.outcome.Diagnostic; detail != "" {
			ui.Text(c, detail).Wrap().TextColor(c.Theme().Danger).Padding(0, 8)
		}
	}
	if state.problem != "" {
		ui.Text(c, gitError(c, state.problem, false)).Wrap().TextColor(c.Theme().Danger).Padding(0, 8)
	}
	d.gitReceiptControls(c)
}

func (d *Desktop) gitReceiptControls(c *ui.Context) {
	if id := d.git.write.requestID; id != "" {
		ui.Row(c.Key("git-receipt")).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 8).Children(func() {
			ui.Text(c, gitLabel(c, "request_id")+" "+id).MinWidth(0).Grow(1).SingleLine().Selectable()
			ui.Button(c.Key("check-git-receipt"), gitLabel(c, "check_receipt")).Shrink(0).
				Disabled(d.git.busy).OnClick(d.checkGitReceipt)
		})
	}
}

func (d *Desktop) gitCommitDialog(c *ui.Context) {
	state := &d.git.write
	if !state.open {
		return
	}
	open := true
	ui.Modal(c.Key("git-local-commit"), &open, func() {
		windowWidth, _ := c.Size()
		ui.Column(c).Width(min(550, windowWidth-48)).Padding(20).Gap(12).Children(func() {
			ui.Text(c, gitLabel(c, "commit")).FontSize(15).Bold()
			ui.Text(c, gitLabel(c, "branch")+"  "+state.review.Branch).TextColor(c.Theme().TextMuted)
			ui.Text(c, gitLabel(c, "staged_files"))
			if len(state.review.Files) == 0 {
				ui.Text(c, gitLabel(c, "nothing_staged")).TextColor(c.Theme().TextMuted)
			} else {
				columns := []ui.TableColumn{
					{Title: gitLabel(c, "path"), ID: "path", MinWidth: 160},
					{Title: gitLabel(c, "state"), ID: "state", Width: 120},
				}
				ui.Table(c.Key("git-staged-review"), &state.stagedList, columns, len(state.review.Files), func(row, col int) {
					file := state.review.Files[row]
					if col == 0 {
						ui.Text(c, file.Path).SingleLine()
					} else {
						ui.Text(c, gitLabel(c, "state."+strings.ToLower(file.Status))).SingleLine()
					}
				}).FillWidth().Height(174)
			}
			message := gitLabel(c, "commit_message")
			ui.TextInput(c.Key("git-commit-message"), &state.message).FillWidth().Height(30).
				Label(message).Placeholder(message).Disabled(d.git.busy || state.requestID != "")
			if state.problem != "" {
				problem := gitError(c, state.problem, false)
				if state.problem == "conflict" {
					problem = gitLabel(c, "error.invalid_request")
				}
				ui.Text(c, problem).Wrap().TextColor(c.Theme().Danger)
			}
			d.gitReceiptControls(c)
			ui.Divider(c)
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				ui.Spacer(c)
				if state.stale {
					ui.Button(c.Key("git-review-staged"), gitLabel(c, "review_staged")).
						Disabled(d.git.busy).OnClick(d.reviewStagedGitDiff)
				}
				ui.Button(c.Key("git-commit-cancel"), gitLabel(c, "cancel")).Disabled(d.git.busy).OnClick(func() {
					state.open, state.problem = false, ""
				})
				ui.PrimaryButton(c.Key("git-commit-confirm"), gitLabel(c, "commit")).
					Label(gitLabel(c, "commit_confirm")).Disabled(!canConfirmGitCommit(state, d.git.busy)).
					OnClick(d.confirmGitCommit)
			})
		})
	})
	if !open && !d.git.busy {
		state.open, state.problem = false, ""
	}
}
