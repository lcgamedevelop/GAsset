package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type svnDraft struct {
	message, request, submitted string
	selected                    map[string]bool
	targets                     []sdk.SvnTarget
}

type svnProjectView struct {
	location      sdk.SvnLocation
	selected      map[string]bool
	selectionNote bool
	rows          ui.ListState
	historyScope  string
	scopes        []sdk.SvnScope
	scopesProblem string
	scopesDirty   bool
	reloadHistory bool
	problem       string
	switchOpen    bool
	switchTarget  string
	switchList    ui.ListState
}

func (g *gitState) isSVN() bool { return g.repository.Backend == gitproject.SVN }

func (g *gitState) canCompare() bool {
	if g.isSVN() {
		return g.scope.svn.comparison
	}
	return g.scope.Comparison
}

func (g *gitState) canCommit() bool {
	if g.isSVN() {
		return g.scope.svn.commit
	}
	return !g.scope.ReadOnly
}

func (g *gitState) svnDraftKey() string { return g.scope.viewKey() + "/" + g.repository.ID }

func (d *Desktop) rememberSVNDraft() {
	g := &d.git
	if !g.isSVN() || g.repository.ID == "" {
		return
	}
	if g.svnDrafts == nil {
		g.svnDrafts = make(map[string]svnDraft)
	}
	if g.write.message == "" && len(g.svn.selected) == 0 && !g.write.pending {
		delete(g.svnDrafts, g.svnDraftKey())
		return
	}
	g.svnDrafts[g.svnDraftKey()] = svnDraft{message: g.write.message, selected: maps.Clone(g.svn.selected),
		request: g.write.requestID, submitted: g.write.submittedMessage, targets: slices.Clone(g.write.targets)}
}

func (g *gitState) restoreSVNDraft() {
	if !g.isSVN() {
		return
	}
	draft := g.svnDrafts[g.svnDraftKey()]
	g.write.message = draft.message
	g.svn = svnProjectView{selected: maps.Clone(draft.selected), reloadHistory: true}
	if g.svn.selected == nil {
		g.svn.selected = make(map[string]bool)
	}
	if draft.request != "" && draft.request == g.write.requestID {
		g.write.submittedMessage, g.write.targets = draft.submitted, draft.targets
		if g.write.outcome.Effects == "committed" {
			if g.write.message == draft.submitted {
				g.write.message = ""
			}
			for _, target := range draft.targets {
				delete(g.svn.selected, target.Path)
			}
		}
	}
	if g.write.outcome.Effects == "unknown" || g.write.requestID != "" && g.write.outcome.Effects == "" &&
		g.write.problem != "receipt_missing" {
		g.write.pending = true
	}
}

func (g *gitState) publishSVNStatus(status sdk.RepositoryStatus) {
	if status.SVN == nil {
		return
	}
	g.svn.location = *status.SVN
	eligible := make(map[string]bool, len(status.Changes))
	for _, change := range status.Changes {
		if change.SVN != nil && change.SVN.Selectable {
			eligible[change.Path] = change.SVN.Subtree
		}
	}
	for name, mode := range g.svn.selected {
		if subtree, ok := eligible[name]; !ok || subtree != mode {
			delete(g.svn.selected, name)
			g.svn.selectionNote = true
		}
	}
}

func (g *gitState) svnTargets() []sdk.SvnTarget {
	targets := make([]sdk.SvnTarget, 0, len(g.svn.selected))
	for name, subtree := range g.svn.selected {
		targets = append(targets, sdk.SvnTarget{Path: name, Subtree: subtree})
	}
	slices.SortFunc(targets, func(a, b sdk.SvnTarget) int { return strings.Compare(a.Path, b.Path) })
	return targets
}

func (d *Desktop) svnChangeSection(c *ui.Context, headerHeight float32) {
	state := &d.git.svn
	changes := d.git.changes
	colors := paletteColors(c)
	rows := &state.rows
	rows.RowHeight = max(30, c.Theme().FontSize+14)
	rows.Selected = &d.git.selected
	rows.Key = func(i int) any { return changes[i].Path }
	columns := []ui.TableColumn{
		{Title: gitLabel(c, "path"), ID: "path", MinWidth: 100},
		{Title: gitLabel(c, "state"), ID: "state", Width: 110},
	}
	if d.git.canCommit() || d.git.scope.svn.add {
		columns = append(columns, ui.TableColumn{ID: "action", Width: 138})
	}
	workspaceTableFrame(c, headerHeight).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Table(c.Key("svn-changes"), rows, columns, len(changes), func(row, col int) {
			change := changes[row]
			switch col {
			case 0:
				ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
					if d.git.canCommit() && change.SVN != nil && change.SVN.Selectable && !change.SVN.Subtree {
						_, checked := state.selected[change.Path]
						ui.Checkbox(c.Key("svn-select"), &checked, "").Label(change.Path).Shrink(0).
							Disabled(d.git.write.running || d.git.write.pending).OnClick(func() {
							if checked {
								state.selected[change.Path] = false
							} else {
								delete(state.selected, change.Path)
							}
							state.selectionNote = false
						})
					}
					ui.Text(c, change.Path).SingleLine().Grow(1).MinWidth(0).Tooltip(change.Path)
				})
			case 1:
				status := gitChangeLabel(c, change.Status)
				hint := status
				if change.SVN != nil && change.SVN.Problem != "" {
					hint = gitError(c, change.SVN.Problem, false)
				}
				ui.Text(c, status).SingleLine().TextColor(colors.muted).Tooltip(hint)
			case 2:
				d.svnChangeAction(c, change)
			}
		}).Fill().OnChange(func() {
			if row := d.git.selected; row >= 0 && row < len(changes) {
				d.loadGitDiff(changes[row])
			}
		})
	})
	if state.selectionNote {
		ui.Text(c, gitLabel(c, "svn_selection_changed")).Wrap().TextColor(colors.muted).Padding(2, 6)
	}
	if !d.git.canCommit() && !d.git.scope.svn.add {
		ui.Text(c, gitLabel(c, "readonly")).Padding(2, 6).TextColor(colors.muted)
	}
}

func (d *Desktop) svnChangeAction(c *ui.Context, change sdk.Change) {
	if change.SVN == nil {
		return
	}
	if change.SVN.Addable && d.git.scope.svn.add {
		ui.Button(c.Key("svn-add"), gitLabel(c, "add")).Height(24).
			Disabled(!d.canMutateSVN()).OnClick(func() { d.mutateSVN("add", change.Path) })
	}
	if change.SVN.Subtree && change.SVN.Selectable && d.git.canCommit() {
		_, checked := d.git.svn.selected[change.Path]
		ui.Checkbox(c.Key("svn-subtree"), &checked, gitLabel(c, "svn_include_subtree")).
			Disabled(d.git.write.running || d.git.write.pending).OnClick(func() {
			if checked {
				d.git.svn.selected[change.Path] = true
			} else {
				delete(d.git.svn.selected, change.Path)
			}
			d.git.svn.selectionNote = false
		})
	}
}

func (d *Desktop) refreshSVNHistory(reload bool) {
	g := &d.git
	repo, previous := g.repository.ID, g.selectedCommit()
	if !reload {
		d.runGitWork(12*time.Second, true, func(ctx context.Context, projects gitproject.Client) func() {
			status, err := projects.Status(ctx, repo, "")
			return func() {
				if err == nil {
					g.publishSVNStatus(status)
				}
				d.scheduleGitRefresh()
			}
		}, func(error) { d.scheduleGitRefresh() })
		return
	}
	readPage := g.svn.reloadHistory || g.historyView.revision == "" || g.historyView.problem != ""
	readScopes := len(g.svn.scopes) == 0 || g.svn.scopesDirty
	g.svn.reloadHistory = false
	g.commitFiles.begin(previous)
	d.runGit(35*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		var page sdk.History
		var scopes sdk.SvnScopes
		var scopeErr, historyErr, filesErr error
		var files sdk.RepositoryStatus
		status, statusErr := projects.Status(ctx, repo, "")
		if readPage {
			page, historyErr = projects.History(ctx, repo, "", nil)
		}
		if previous != "" && historyErr == nil && (!readPage || slices.ContainsFunc(page.Commits, func(row sdk.Commit) bool {
			return row.Hash == previous
		})) {
			files, filesErr = projects.Status(ctx, repo, previous)
		}
		if readScopes {
			scopeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			scopes, scopeErr = projects.SVNScopes(scopeCtx, repo)
			cancel()
		}
		return func() {
			if statusErr == nil {
				g.publishSVNStatus(status)
			}
			if historyErr != nil {
				g.historyView.problem = historyErr.Error()
			} else if readPage {
				g.historyView.problem = ""
				d.setGitHistory(page, previous)
			}
			if current := g.selectedCommit(); current != "" && current == previous {
				if filesErr != nil {
					g.commitFiles.fail(previous, filesErr)
				} else if historyErr == nil {
					g.commitFiles.publish(previous, files.Changes)
					g.commitFiles.truncated = files.Truncated
				}
			}
			if readScopes {
				if d.publishSVNScopes(scopes, scopeErr) {
					d.loadGit()
					return
				}
			}
			d.scheduleGitRefresh()
		}
	}, func(err error) {
		g.historyView.problem = err.Error()
		g.commitFiles.fail(previous, err)
		d.scheduleGitRefresh()
	})
}

func (d *Desktop) publishSVNScopes(value sdk.SvnScopes, err error) bool {
	if err != nil {
		d.git.svn.scopesProblem = err.Error()
		return false
	}
	state := &d.git.svn
	state.scopesProblem, state.scopes, state.scopesDirty = "", value.Scopes, false
	selected := state.historyScope
	if selected != "" && selected != "current" && !slices.ContainsFunc(state.scopes, func(item sdk.SvnScope) bool { return item.ID == selected }) {
		state.historyScope = "current"
		d.resetSVNHistory()
		return true
	}
	return false
}

func (d *Desktop) svnHistoryControl(c *ui.Context) {
	state := &d.git.svn
	current := gitLabel(c, "svn_current_location")
	selected := current
	for _, item := range state.scopes {
		if item.ID == state.historyScope {
			selected = item.Location
			break
		}
	}
	ui.Row(c.Key("svn-history-controls")).FillWidth().MinHeight(28).Gap(8).AlignItems(ui.Center).Padding(2, 6).
		Children(func() {
			ui.Text(c, gitLabel(c, "svn_history_location")).SingleLine().TextColor(c.Theme().TextMuted)
			shellRow(c.Key("svn-history-scope"), selected+" ▾", nil, false).Height(25).Padding(0, 8).
				MinWidth(0).Shrink(1).Label(gitLabel(c, "svn_history_location")).Disabled(d.git.busy).
				PopoverMenuButton(func(menu *ui.Menu) {
					if menu.Item(current).ID("current").Chosen() {
						d.selectSVNHistory("current")
					}
					for _, item := range state.scopes {
						if item.ID != "current" && menu.Item(item.Location).ID(item.ID).Chosen() {
							d.selectSVNHistory(item.ID)
						}
					}
				})
			if state.scopesProblem != "" || d.git.historyView.problem != "" {
				problem := state.scopesProblem
				if problem == "" {
					problem = d.git.historyView.problem
				}
				text := gitError(c, problem, false)
				ui.Text(c, text).SingleLine().MinWidth(0).Grow(1).Tooltip(text).TextColor(c.Theme().Danger)
				ui.Button(c.Key("svn-retry-history"), gitLabel(c, "retry")).Height(24).Disabled(d.git.busy).OnClick(func() {
					d.loadSVNScopes(false)
				})
			}
		})
}

func (d *Desktop) selectSVNHistory(scope string) {
	state := &d.git.svn
	if state.historyScope == scope || state.historyScope == "" && scope == "current" {
		return
	}
	state.historyScope = scope
	d.resetSVNHistory()
	d.loadGit()
}

func (d *Desktop) resetSVNHistory() {
	d.git.svn.reloadHistory = true
	d.git.history, d.git.historyNext, d.git.historyHead = nil, "", ""
	d.git.historyView.revision = ""
	d.git.commitList, d.git.commit = nil, -1
	d.git.commitFiles.setCommit("")
	d.git.file = ""
	d.clearGitDiff()
}

func (d *Desktop) canMutateSVN() bool {
	g := &d.git
	return g.isSVN() && g.svn.location.StatusRevision != "" && !g.busy &&
		!g.write.running && !g.write.open && !g.write.pending
}

func (d *Desktop) svnWorkingLocation(c *ui.Context) {
	state := &d.git.svn
	location := state.location.Location
	if location == "" {
		location = gitLabel(c, "reading")
	}
	switch state.location.RevisionState {
	case "uniform":
		location += " · r" + state.location.WorkingRevision
	case "mixed":
		location += " · " + gitLabel(c, "svn_mixed_revisions")
	case "incomplete":
		location += " · " + gitLabel(c, "svn_revision_unknown")
	}
	if !d.git.scope.svn.update && !d.git.scope.svn.switchLocation {
		ui.Text(c, location).SingleLine().MinWidth(0).Tooltip(location)
		return
	}
	shellRow(c.Key("svn-working-location"), location+" ▾", nil, false).Height(28).Padding(0, 8).
		MinWidth(0).Shrink(1).Tooltip(location).Disabled(!d.canMutateSVN()).
		PopoverMenuButton(func(menu *ui.Menu) {
			if d.git.scope.svn.update && menu.Item(gitLabel(c, "svn_update")).ID("update").Chosen() {
				d.mutateSVN("update", "")
			}
			if d.git.scope.svn.switchLocation {
				label := gitLabel(c, "svn_switch")
				if !state.location.CanSwitch {
					label = gitLabel(c, "svn_switch_dirty")
				}
				if menu.Item(label).ID("switch").Disabled(!state.location.CanSwitch).Chosen() {
					d.loadSVNScopes(true)
				}
			}
		})
}

func (d *Desktop) loadSVNScopes(switching bool) {
	g := &d.git
	if switching && !d.canMutateSVN() {
		return
	}
	if switching {
		g.svn.switchOpen, g.svn.switchTarget = true, ""
		g.svn.switchList = ui.ListState{}
	}
	repo := g.repository.ID
	d.runGit(18*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		value, err := projects.SVNScopes(ctx, repo)
		return func() {
			d.publishSVNScopes(value, err)
			if switching {
				return
			}
			g.svn.reloadHistory = true
			d.loadGit()
		}
	}, func(err error) { g.svn.scopesProblem = err.Error() })
}

func (d *Desktop) svnSwitchDialog(c *ui.Context) {
	state := &d.git.svn
	if !state.switchOpen {
		return
	}
	ui.Modal(c.Key("svn-switch-dialog"), &state.switchOpen, func() {
		width, height := c.Size()
		ui.Column(c).Width(min(510, max(200, width-32))).Padding(16).Gap(8).Children(func() {
			ui.Text(c, gitLabel(c, "svn_switch")).FontSize(15).Bold()
			gitRegistrationValue(c, gitLabel(c, "svn_current_location"), state.location.Location)
			ui.Text(c, gitLabel(c, "svn_switch_destination")).TextColor(c.Theme().TextMuted)
			var candidates []sdk.SvnScope
			for _, item := range state.scopes {
				if item.ID != "current" && item.Location != state.location.Location {
					candidates = append(candidates, item)
				}
			}
			if d.git.busy {
				ui.Text(c, gitLabel(c, "reading")).TextColor(c.Theme().TextMuted)
			} else if state.scopesProblem != "" {
				ui.Text(c, gitError(c, state.scopesProblem, false)).Wrap().TextColor(c.Theme().Danger)
			} else if len(candidates) == 0 {
				ui.Text(c, gitLabel(c, "svn_switch_empty")).Wrap().TextColor(c.Theme().TextMuted)
			} else {
				state.switchList.RowHeight = max(30, c.Theme().FontSize+12)
				state.switchList.Key = func(index int) any { return candidates[index].ID }
				ui.List(c.Key("svn-switch-locations"), &state.switchList, len(candidates), func(index int) {
					item := candidates[index]
					shellRow(c.Key(item.ID), item.Location, nil, state.switchTarget == item.ID).FillWidth().Height(state.switchList.RowHeight).
						Padding(0, 6).OnClick(func() { state.switchTarget = item.ID })
				}).FillWidth().Height(min(240, height/3, state.switchList.RowHeight*float32(len(candidates))))
			}
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				ui.Spacer(c)
				ui.Button(c.Key("svn-switch-cancel"), gitLabel(c, "cancel")).OnClick(func() { state.switchOpen = false })
				ui.PrimaryButton(c.Key("svn-switch-confirm"), gitLabel(c, "svn_switch_confirm")).
					Disabled(!d.canMutateSVN() || state.switchTarget == "" || state.scopesProblem != "").
					OnClick(func() {
						state.switchOpen = false
						d.mutateSVN("switch", state.switchTarget)
					})
			})
		})
	})
}

func (d *Desktop) svnOutcomeLabel(c *ui.Context, receipt sdk.CommitReceipt) string {
	label := gitLabel(c, "outcome."+receipt.Effects)
	if receipt.Effects == "completed" {
		label = gitLabel(c, "svn_done_"+receipt.Operation)
	}
	if receipt.Revision != "" {
		label += " · r" + receipt.Revision
	}
	if count := len(receipt.Conflicts); count != 0 {
		label += " · " + fmt.Sprintf(gitLabel(c, "svn_conflicts"), count)
	}
	return label
}

func (d *Desktop) mutateSVN(action, target string) {
	if !d.canMutateSVN() {
		return
	}
	g := &d.git
	state := &g.write
	id, version, request := g.repository.ID, g.svn.location.StatusRevision, rand.Text()
	state.running, state.problem = true, ""
	d.runGit(85*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		if err := d.trackGitRequest(projects, id, request); err != nil {
			return func() { state.running, state.problem = false, err.Error() }
		}
		var receipt sdk.CommitReceipt
		var err error
		switch action {
		case "add":
			receipt, err = projects.AddSVN(ctx, id, request, version, target)
		case "update":
			receipt, err = projects.UpdateSVN(ctx, id, request, version)
		case "switch":
			receipt, err = projects.SwitchSVN(ctx, id, request, version, target)
		}
		return func() {
			state.running, state.requestID = false, request
			state.outcome = sdk.CommitReceipt{RequestID: request, Operation: action}
			g.svn.reloadHistory = true
			if err != nil {
				state.pending, state.problem = !svnRejected(err), err.Error()
				if state.pending {
					state.outcome.Effects = "unknown"
				}
			} else {
				state.acceptCommitReceipt(receipt, false)
			}
			if action == "switch" || action == "update" {
				g.svn.scopesDirty = true
			}
			if action == "switch" && receipt.Effects == "completed" &&
				(g.svn.historyScope == "" || g.svn.historyScope == "current") {
				d.resetSVNHistory()
			}
			// The next status read is independent of the operation receipt.
			d.loadGit()
		}
	}, func(err error) { state.problem = err.Error() })
}

func svnRejected(err error) bool {
	if err == nil {
		return false
	}
	for _, code := range []error{gitproject.ErrVersionConflict, gitproject.ErrInvalidPath, gitproject.ErrPermission,
		gitproject.ErrMissing, gitproject.ErrNotRepository, gitproject.ErrProviderClosed, sdk.GitStaleOwner,
		sdk.GitPathTooLong, sdk.SvnClientUnavailable} {
		if errors.Is(err, code) || err.Error() == code.Error() {
			return true
		}
	}
	return err.Error() == "svn_out_of_date" || strings.HasPrefix(err.Error(), "svn_parent_required: ")
}
