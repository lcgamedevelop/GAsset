package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitWriteState struct {
	open             bool
	running          bool
	stale            bool
	pending          bool
	submittedMessage string
	requestID        string
	message          string
	problem          string
	review           sdk.CommitReview
	outcome          sdk.CommitReceipt
	stagedList       ui.ListState
}

func (d *Desktop) setGitStaged(change sdk.Change) {
	state := &d.git.write
	if d.git.scope.ReadOnly || d.git.busy || state.open || state.pending || d.git.view != 0 ||
		change.Path == "" || d.git.repository.ID == "" {
		return
	}
	id := d.git.repository.ID
	sameFile := d.git.file == change.Path
	selectedVersion := d.git.staged
	state.running, state.problem = true, ""
	d.git.fileChanges.indexNotice, d.git.fileChanges.indexProblem, d.git.fileChanges.indexPath = "", "", ""
	d.runGit(30*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		status, err := projects.SetStaged(ctx, id, change.Path, !change.Staged)
		var stagedProblem string
		if err == nil && status.StatusProblem == "" {
			status, stagedProblem = completeGitFileStatus(ctx, projects, id, status, true)
		}
		return func() {
			state.running = false
			if err != nil {
				state.problem = err.Error()
				d.refreshGit(false)
				return
			}
			if status.StatusProblem != "" {
				d.git.fileChanges.indexNotice = "stage_succeeded"
				if change.Staged {
					d.git.fileChanges.indexNotice = "unstage_succeeded"
				}
				d.git.fileChanges.indexProblem = status.StatusProblem
				if sameFile {
					d.git.fileChanges.indexPath = change.Path
					d.git.fileChanges.indexStaged = selectedVersion
					if selectedVersion == change.Staged {
						d.git.fileChanges.indexStaged = !selectedVersion
					}
				}
				d.refreshGit(false)
				return
			}
			d.publishGitFileStatus(status, stagedProblem)
			d.git.statusReady = true
			if sameFile {
				target := selectedVersion
				if selectedVersion == change.Staged {
					target = !change.Staged
				}
				staged := gitStageSelectionAfterWrite(d.git.changes, change.Path, target)
				i := gitChangeIndex(d.git.changes, change.Path, staged)
				if i >= 0 {
					d.git.selected = i
					d.loadGitDiff(d.git.changes[i])
					return
				}
			}
			d.git.selected = gitChangeIndex(d.git.changes, d.git.file, d.git.staged)
			if d.git.selected < 0 && d.git.file != "" {
				d.git.file = ""
				d.clearGitDiff()
			}
			d.scheduleGitRefresh()
		}
	}, func(err error) { state.problem = err.Error() })
}

func gitStageSelectionAfterWrite(changes []sdk.Change, path string, preferred bool) bool {
	if gitChangeIndex(changes, path, preferred) >= 0 {
		return preferred
	}
	return !preferred
}

func gitChangeIndex(changes []sdk.Change, path string, staged bool) int {
	if path == "" {
		return -1
	}
	return slices.IndexFunc(changes, func(change sdk.Change) bool { return change.Path == path && change.Staged == staged })
}

func validGitCommitMessage(message string) bool {
	return len(message) <= 8192 && strings.TrimSpace(message) != "" && !strings.ContainsRune(message, 0)
}

func (d *Desktop) canReviewGitCommit() bool {
	state := &d.git.write
	return d.git.view == 0 && d.git.repository.ID != "" && !d.git.scope.ReadOnly &&
		d.git.statusReady && !d.git.busy && !state.running && !state.open && !state.pending &&
		hasGitStagedChanges(d.git.changes) && validGitCommitMessage(state.message)
}

func (d *Desktop) prepareGitCommit() {
	if !d.canReviewGitCommit() {
		return
	}
	id := d.git.repository.ID
	state := &d.git.write
	state.running, state.problem = true, ""
	d.runGit(15*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		review, err := projects.PrepareCommit(ctx, id)
		return func() {
			state.running = false
			if err != nil {
				state.problem = err.Error()
				return
			}
			state.review, state.open, state.stale = review, true, false
			state.requestID, state.submittedMessage = "", ""
			state.stagedList = ui.ListState{}
			if review.HasConflicts {
				state.problem = "conflict"
			}
		}
	}, func(err error) { state.problem = err.Error() })
}

func (d *Desktop) confirmGitCommit() {
	state := &d.git.write
	if d.git.scope.ReadOnly || !canConfirmGitCommit(state, d.git.busy) {
		return
	}
	id, revision, message := d.git.repository.ID, state.review.Revision, state.message
	if state.requestID == "" || state.outcome.Effects == "failed" {
		state.requestID = rand.Text()
	}
	requestID := state.requestID
	state.submittedMessage = message
	state.outcome = sdk.CommitReceipt{}
	state.running, state.pending, state.problem = true, true, ""
	d.runGit(80*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		if err := d.trackGitRequest(projects, id, requestID); err != nil {
			return func() {
				state.running, state.pending, state.problem = false, false, err.Error()
			}
		}
		receipt, err := projects.Commit(ctx, requestID, id, revision, message)
		return func() {
			state.running = false
			if err != nil {
				state.problem = err.Error()
				state.stale = errors.Is(err, gitproject.ErrVersionConflict) || errors.Is(err, sdk.GitStaleOwner)
				state.pending = !state.stale && !errors.Is(err, gitproject.ErrInvalidPath) &&
					!errors.Is(err, gitproject.ErrPermission) && !errors.Is(err, gitproject.ErrMissing) &&
					!errors.Is(err, gitproject.ErrNotRepository) && !errors.Is(err, gitproject.ErrProviderClosed)
				return
			}
			if state.acceptCommitReceipt(receipt, false) {
				d.refreshAfterGitCommit(receipt)
			}
		}
	}, func(err error) {
		state.pending, state.problem = false, err.Error()
	})
}

func canConfirmGitCommit(state *gitWriteState, busy bool) bool {
	return state.open && !busy && !state.running && !state.pending && !state.stale &&
		state.review.CanCommit && validGitCommitMessage(state.message)
}

func (s *gitWriteState) acceptCommitReceipt(receipt sdk.CommitReceipt, checked bool) bool {
	if receipt.RequestID == "" || receipt.RequestID != s.requestID {
		return false
	}
	// A returned unknown result has finished its request even if saving the
	// journal failed and a later read still finds the admission.
	if checked && receipt.Effects == "admitted" && s.outcome.Effects == "unknown" {
		receipt.Effects = "unknown"
	}
	s.outcome = receipt
	switch receipt.Effects {
	case "committed":
		if s.submittedMessage != "" && s.message == s.submittedMessage {
			s.message = ""
		}
		s.submittedMessage, s.pending, s.open = "", false, false
		return true
	case "partial":
		s.submittedMessage, s.pending, s.open = "", false, false
		return true
	case "unknown":
		if checked {
			s.pending, s.open = false, false
			return true
		}
		s.pending = true
	case "admitted":
		s.pending = true
	case "failed":
		s.pending = false
		if receipt.Diagnostic != "" {
			s.problem = receipt.Diagnostic
		}
	}
	return false
}

func (d *Desktop) refreshAfterGitCommit(receipt sdk.CommitReceipt) {
	if receipt.Effects == "committed" {
		d.git.history, d.git.commitList = nil, nil
		d.git.historyHead, d.git.historyNext = "", ""
		d.git.historyView.graph, d.git.historyView.revision = gitHistoryGraph{}, ""
	}
	d.loadGit()
}

func (d *Desktop) reviewStagedGitDiff() {
	id := d.git.repository.ID
	state := &d.git.write
	state.open = false
	d.git.view, d.git.commit, d.git.selected = 0, -1, -1
	d.git.file = ""
	d.clearGitDiff()
	d.runGit(15*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		status, stagedProblem, err := readGitFileStatus(ctx, projects, id, true)
		return func() {
			if err != nil {
				state.problem = err.Error()
				return
			}
			d.publishGitFileStatus(status, stagedProblem)
			for i, file := range d.git.changes {
				if file.Staged && file.Path != "" {
					d.git.selected = i
					d.loadGitDiff(file)
					return
				}
			}
			d.scheduleGitRefresh()
		}
	}, func(err error) { state.problem = err.Error() })
}

func (d *Desktop) gitWriteStatus(c *ui.Context) {
	state := &d.git.write
	if state.open {
		return
	}
	if effects := state.outcome.Effects; effects != "" && effects != "failed" {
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
		windowWidth, windowHeight := c.Size()
		ui.Column(c).Width(min(550, windowWidth-48)).Padding(16).Gap(8).Children(func() {
			ui.Text(c, gitLabel(c, "commit")).FontSize(15).Bold()
			ui.Text(c, gitCommitTarget(c, state.review.Branch)).TextColor(c.Theme().TextMuted)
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
				}).FillWidth().Height(min(174, max(44, windowHeight/4)))
			}
			message := gitLabel(c, "commit_message")
			ui.Text(c, message).TextColor(c.Theme().TextMuted)
			ui.Scroll(c.Key("git-reviewed-message")).FillWidth().MaxHeight(min(100, max(32, windowHeight/6))).Shrink(0).Children(func() {
				ui.Text(c, state.message).FillWidth().Wrap().Selectable()
			})
			if state.problem != "" {
				problem := gitError(c, state.problem, false)
				if state.problem == "conflict" {
					problem = gitLabel(c, "error.invalid_request")
				}
				ui.Text(c, problem).Wrap().TextColor(c.Theme().Danger)
			}
			if state.pending && state.problem == "" {
				effects := state.outcome.Effects
				if effects == "" {
					effects = "unknown"
				}
				ui.Text(c, gitLabel(c, "outcome."+effects)).Wrap().TextColor(c.Theme().TextMuted)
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
