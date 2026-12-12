package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitState struct {
	scope        gitScope
	viewIDs      map[string]string
	list         gitproject.List
	repository   gitproject.Registered
	registration *gitRegistration
	show         bool
	busy         bool
	generation   uint64
	operation    context.CancelFunc
	poll         context.CancelFunc
	nextRefresh  *time.Timer
	view         int
	branch       string
	message      string
	changes      []sdk.Change
	history      []sdk.Commit
	historyView  gitHistoryView
	commitFiles  gitCommitFilesView
	historyHead  string
	historyNext  string
	historySplit float32
	selected     int
	commit       int
	fileChanges  gitFileChangesView
	commitList   *ui.ListState
	diff         *editor.DiffState
	lastDiff     sdk.Difference
	comparison   *gitComparisonView
	file         string
	staged       bool
	layout       editor.DiffLayout
	split        float32
	statusReady  bool
	write        gitWriteState
	svn          svnProjectView
	svnDrafts    map[string]svnDraft
}

type gitScope struct {
	mcpTarget
	Generation        string
	ReadOnly          bool
	BatchRegistration bool
	Comparison        bool
	BranchHistory     bool
	Site              string
	svn               svnCapabilities
}

func gitLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.git."+key)
}

func gitError(c *ui.Context, message string, registration bool) string {
	if code, path, ok := strings.Cut(message, ": "); ok && strings.HasPrefix(code, "svn_") {
		label := gitLabel(c, "error."+code)
		if label != "gasset.git.error."+code {
			return label + " " + path
		}
	}
	if registration {
		label := gitLabel(c, "registration_error."+message)
		if label != "gasset.git.registration_error."+message {
			return label
		}
	}
	label := gitLabel(c, "error."+message)
	if label != "gasset.git.error."+message {
		return label
	}
	return message
}

func (d *Desktop) openGit(provider string) {
	owner, enabled := d.providers.Find(provider)
	if !enabled || d.session == nil {
		return
	}
	d.openGitScope(gitScope{mcpTarget: mcpTarget{Session: d.session}, Generation: owner.Generation,
		Comparison: sdk.SupportsGitComparison(owner.Actions), BranchHistory: slices.Contains(owner.Actions, sdk.GitBranchesAction),
		svn: localSVNCapabilities(owner.Actions)})
}

func (d *Desktop) openGitScope(scope gitScope) {
	if d.git.show && d.git.scope == scope {
		return
	}
	d.closeGitPage()
	d.closePreview()
	d.pluginUI.show = false
	d.git.scope = scope
	d.git.show, d.git.split = true, 440
	d.loadGitProjects()
}

func (d *Desktop) stopGitWork() {
	d.git.generation++
	if d.git.poll != nil {
		d.git.poll()
		d.git.poll = nil
	}
	if d.git.operation != nil {
		d.git.operation()
		d.git.operation = nil
	}
	if d.git.nextRefresh != nil {
		d.git.nextRefresh.Stop()
		d.git.nextRefresh = nil
	}
	d.git.busy = false
}

func (d *Desktop) closeGitPage() {
	d.rememberSVNDraft()
	d.closeGitRegistration()
	d.stopGitWork()
	d.git.show = false
	d.git.scope = gitScope{}
	d.git.repository = gitproject.Registered{}
	d.git.list = gitproject.List{}
	d.git.write = gitWriteState{}
	d.git.svn = svnProjectView{}
	d.git.commitFiles, d.git.fileChanges = gitCommitFilesView{}, gitFileChangesView{}
	d.clearGitDiff()
}

func (d *Desktop) runGit(timeout time.Duration, work func(context.Context, gitproject.Client) func(), onFailure ...func(error)) {
	d.runGitWork(timeout, false, work, onFailure...)
}

func (d *Desktop) runGitWork(timeout time.Duration, background bool, work func(context.Context, gitproject.Client) func(), onFailure ...func(error)) {
	scope := d.git.scope
	if !scope.assigned() || !d.git.show {
		return
	}
	if background {
		if d.git.busy || d.git.poll != nil {
			return
		}
	} else {
		d.stopGitWork()
	}
	epoch := d.git.generation
	end := func() {}
	if scope.Session != nil {
		var err error
		end, err = scope.Session.BeginWork()
		if err != nil {
			d.git.message = err.Error()
			if !background {
				d.git.write.running = false
			}
			if len(onFailure) > 0 {
				onFailure[0](err)
			}
			return
		}
	}
	ctx, cancel := context.WithTimeout(scope.context(d.context), timeout)
	if background {
		d.git.poll = cancel
	} else {
		d.git.operation = cancel
		d.git.busy = true
	}
	viewKey := scope.viewKey()
	viewID := d.git.viewIDs[viewKey]
	backend, historyScope := d.git.repository.Backend, d.git.svn.historyScope
	go func() {
		defer end()
		defer cancel()
		client, closeClient, err := scope.connect(ctx, d.localMCP)
		defer closeClient()
		client.Backend, client.Scope = backend, historyScope
		if err == nil && !background {
			viewID, err = desktopGitView(ctx, client, viewID)
			client.ViewID = viewID
		}
		var publish func()
		if err == nil {
			publish = work(ctx, client)
		}
		d.window.Update(func() {
			if d.closing || !d.git.show || d.git.scope != scope || d.git.generation != epoch {
				return
			}
			if background {
				d.git.poll = nil
			} else {
				d.git.operation, d.git.busy = nil, false
			}
			if err != nil {
				d.git.message = err.Error()
				if !background {
					d.git.write.running = false
				}
				if len(onFailure) > 0 {
					onFailure[0](err)
				}
				return
			}
			if !background {
				if d.git.viewIDs == nil {
					d.git.viewIDs = make(map[string]string)
				}
				d.git.viewIDs[viewKey] = viewID
			}
			publish()
		})
	}()
}

func desktopGitView(ctx context.Context, client gitproject.Client, current string) (string, error) {
	var view library.LogicalView
	if current != "" {
		err := client.Connection.CallTool(ctx, "gasset.framework.view.state", client.Workspace,
			map[string]string{"view_session_id": current}, &view)
		if err == nil {
			return view.ID, nil
		}
		if !errors.Is(err, remote.ErrStale) {
			return "", err
		}
	}
	err := client.Connection.CallTool(ctx, "gasset.framework.view.open", client.Workspace, struct{}{}, &view)
	return view.ID, err
}

func (d *Desktop) loadGitProjects() {
	d.rememberSVNDraft()
	d.git.repository = gitproject.Registered{}
	d.git.svn = svnProjectView{}
	d.git.message, d.git.file = "", ""
	d.git.commitFiles, d.git.fileChanges = gitCommitFilesView{}, gitFileChangesView{}
	d.clearGitDiff()
	d.git.statusReady, d.git.write = false, gitWriteState{}
	hasSVN := d.git.scope.svn.available
	d.runGit(20*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		list, err := projects.List(ctx)
		var svnList gitproject.List
		var svnErr error
		if hasSVN {
			projects.Backend = gitproject.SVN
			svnList, svnErr = projects.List(ctx)
		}
		return func() {
			d.git.list = list
			d.git.list.Repositories = append(d.git.list.Repositories, svnList.Repositories...)
			if svnList.Selected != "" {
				d.git.list.Selected = svnList.Selected
			}
			if err != nil {
				d.git.message = err.Error()
			}
			if svnErr != nil {
				d.git.svn.problem = svnErr.Error()
			}
		}
	})
}

func (d *Desktop) openGitRepository(repository gitproject.Registered) {
	d.git.message = ""
	d.runGit(10*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		projects.Backend = repository.Backend
		err := projects.Select(ctx, repository.ID)
		var outcome sdk.CommitReceipt
		var problem string
		if err == nil {
			outcome, problem = d.recentGitOutcome(ctx, projects, repository.ID)
		}
		return func() {
			if err != nil {
				d.git.message = err.Error()
				return
			}
			d.git.repository, d.git.list.Selected = repository, repository.ID
			d.git.write = gitWriteState{requestID: outcome.RequestID, outcome: outcome, problem: problem, pending: outcome.Effects == "admitted"}
			d.git.restoreSVNDraft()
			d.git.view, d.git.commit, d.git.selected = 0, -1, -1
			d.git.file, d.git.branch = "", ""
			d.git.changes, d.git.history = nil, nil
			d.clearGitDiff()
			d.git.historyHead, d.git.historyNext, d.git.historySplit = "", "", 56
			d.git.historyView = gitHistoryView{}
			d.git.commitFiles, d.git.fileChanges = gitCommitFilesView{}, gitFileChangesView{}
			d.git.commitList = nil
			d.loadGit()
		}
	})
}

func (d *Desktop) removeGitRepository(repository gitproject.Registered) {
	d.runGit(10*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		projects.Backend = repository.Backend
		_, err := projects.Remove(ctx, repository.ID)
		return func() {
			if err != nil {
				d.git.message = err.Error()
				return
			}
			d.loadGitProjects()
		}
	})
}

func (d *Desktop) loadGit() {
	if d.git.view == 1 {
		d.git.historyView.problem = ""
	}
	d.refreshGit(true)
}

func (d *Desktop) refreshGit(refreshComparison bool) {
	if d.git.isSVN() && d.git.view == 1 {
		d.refreshSVNHistory(refreshComparison)
		return
	}
	repo, view, previously := d.git.repository.ID, d.git.view, d.git.selectedCommit()
	file, selectedStaged := d.git.file, d.git.staged
	comparing, dark := d.git.canCompare(), mygo.Theme.IsDark()
	canWrite := !d.git.scope.ReadOnly
	moveSelection := view == 0 && file != "" && d.git.fileChanges.indexPath == file
	targetStaged := d.git.fileChanges.indexStaged
	const visualRefreshInterval = 10 * time.Second
	retainComparison := !refreshComparison && !moveSelection && d.git.comparison != nil &&
		d.git.comparison.result.Visual && (view == 1 || time.Since(d.git.comparison.readAt) < visualRefreshInterval)
	historyView := d.git.historyView
	branchHistory := d.git.scope.BranchHistory
	cached := sdk.History{Head: d.git.historyHead, Cursor: d.git.historyNext, Commits: d.git.history,
		Revision: historyView.revision, BranchRevision: historyView.branches.Revision}
	if repo == "" {
		return
	}
	if view == 1 && (refreshComparison || !d.git.commitFiles.ready) {
		d.git.commitFiles.begin(previously)
	}
	timeout := 15 * time.Second
	if view == 1 && branchHistory && !historyView.plain {
		timeout = 30 * time.Second
	}
	if comparing && !retainComparison && file != "" {
		timeout = 55 * time.Second
	}
	d.runGitWork(timeout, !refreshComparison, func(ctx context.Context, projects gitproject.Client) func() {
		staged := selectedStaged
		var status sdk.RepositoryStatus
		var stagedProblem string
		var statusReady bool
		var history sdk.History
		var branches sdk.GitBranches
		var ref string
		var refMissing bool
		var historyReady bool
		var committed sdk.RepositoryStatus
		var committedReady bool
		var result sdk.Difference
		var visual *gitComparisonView
		var err error
		if view == 0 {
			status, stagedProblem, err = readGitFileStatus(ctx, projects, repo, canWrite)
			statusReady = err == nil
			if statusReady && moveSelection {
				staged = gitStageSelectionAfterWrite(status.Changes, file, targetStaged)
			}
			if err == nil && !retainComparison && file != "" && slices.ContainsFunc(status.Changes, func(change sdk.Change) bool {
				return change.Path == file && change.Staged == staged
			}) {
				result, visual, err = readGitComparison(ctx, projects, repo, "", file, staged, comparing, dark)
			}
		} else {
			history, branches, ref, refMissing, err = readDesktopGitHistory(ctx, projects, repo,
				cached, historyView, branchHistory)
			historyReady = err == nil
			if err == nil && previously != "" && slices.ContainsFunc(history.Commits, func(commit sdk.Commit) bool {
				return commit.Hash == previously
			}) {
				committed, err = projects.Status(ctx, repo, previously)
				committedReady = err == nil
				if err == nil && !retainComparison && file != "" && slices.ContainsFunc(committed.Changes, func(change sdk.Change) bool {
					return change.Path == file
				}) {
					result, visual, err = readGitComparison(ctx, projects, repo, previously, file, false, comparing, dark)
				}
			}
		}
		return func() {
			d.scheduleGitRefresh()
			d.git.message = ""
			if view == 0 && !statusReady && d.git.fileChanges.indexProblem != "" {
				return
			}
			if err != nil {
				d.git.message = err.Error()
				if !historyReady && !statusReady {
					if view == 1 {
						d.git.historyView.problem = err.Error()
						d.git.commitFiles.fail(previously, err)
						if len(d.git.history) == 0 {
							d.git.publishHistoryBranches(branches)
						}
					}
					return
				}
			}
			if view == 0 {
				d.git.statusReady = true
				d.publishGitFileStatus(status, stagedProblem)
			} else {
				if branchHistory {
					d.git.historyView.ref = ref
					d.git.publishHistoryBranches(branches)
					if refMissing {
						d.git.historyView.notice = string(sdk.GitBranchMissing)
					}
					d.git.historyView.problem = ""
				}
				d.setGitHistory(history, previously)
				current := d.git.selectedCommit()
				d.git.commitFiles.setCommit(current)
				if committedReady {
					d.git.commitFiles.publish(previously, committed.Changes)
					d.git.commitFiles.truncated = committed.Truncated
				} else if err != nil {
					d.git.commitFiles.fail(previously, err)
				}
			}
			changes := d.git.changes
			if view == 1 {
				changes = d.git.commitFiles.changes
			}
			index := slices.IndexFunc(changes, func(change sdk.Change) bool {
				return change.Path != "" && change.Path == file && change.Staged == staged
			})
			if view == 0 {
				d.git.selected = index
				if index >= 0 {
					d.git.staged = staged
				}
			}
			if index < 0 {
				d.git.file = ""
				d.clearGitDiff()
			} else if err == nil && !retainComparison {
				d.publishGitComparison(result, visual)
			} else if selectedStaged != staged {
				d.clearGitDiff()
			}
		}
	}, func(err error) {
		d.scheduleGitRefresh()
		if view == 0 && d.git.fileChanges.indexProblem != "" {
			d.git.message = ""
		}
		if view == 1 {
			d.git.historyView.problem = err.Error()
			d.git.commitFiles.fail(previously, err)
		}
	})
}

func (d *Desktop) setGitHistory(page sdk.History, selected string) {
	view := &d.git.historyView
	if page.Head != d.git.historyHead || page.Revision != view.revision || len(page.Commits) < len(view.graph.rows) {
		d.git.commitList = nil
		view.graph = gitHistoryGraph{}
		view.pageProblem = ""
	}
	view.revision = page.Revision
	if page.Revision != "" && !d.git.isSVN() {
		view.graph.appendRows(page.Commits[len(view.graph.rows):])
	}
	d.git.history, d.git.historyHead, d.git.historyNext = page.Commits, page.Head, page.Cursor
	d.git.commit = slices.IndexFunc(page.Commits, func(commit sdk.Commit) bool { return commit.Hash == selected })
}

func (d *Desktop) moreGitHistory() {
	repo, cursor := d.git.repository.ID, d.git.historyNext
	if d.git.busy || d.git.view != 1 || repo == "" || cursor == "" {
		return
	}
	view := &d.git.historyView
	selected, ref, revision := d.git.selectedCommit(), view.ref, view.revision
	view.pageProblem = ""
	d.runGit(15*time.Second, func(ctx context.Context, projects gitproject.Client) func() {
		page, err := projects.History(ctx, repo, cursor, nil, ref)
		if errors.Is(err, gitproject.ErrVersionConflict) || (err == nil && page.Revision != revision) {
			return d.loadGit
		}
		return func() {
			d.scheduleGitRefresh()
			if err != nil {
				view.pageProblem = err.Error()
				return
			}
			page.Commits = slices.Concat(d.git.history, page.Commits)
			d.setGitHistory(page, selected)
		}
	}, func(err error) { view.pageProblem = err.Error() })
}

func (d *Desktop) scheduleGitRefresh() {
	repo, epoch := d.git.repository.ID, d.git.generation
	d.git.nextRefresh = time.AfterFunc(1500*time.Millisecond, func() {
		d.window.Update(func() {
			if d.git.generation != epoch {
				return
			}
			d.git.nextRefresh = nil
			if !d.closing && d.git.show && !d.pluginUI.show && !d.git.write.open && !d.git.busy && d.git.repository.ID == repo {
				d.refreshGit(false)
			}
		})
	})
}

func (g *gitState) selectedCommit() string {
	if g.view == 1 && g.commit >= 0 && g.commit < len(g.history) {
		return g.history[g.commit].Hash
	}
	return ""
}

func (d *Desktop) loadGitDiff(change sdk.Change) {
	repo, commit := d.git.repository.ID, d.git.selectedCommit()
	d.git.file, d.git.staged, d.git.message = change.Path, change.Staged, ""
	d.clearGitDiff()
	comparing := d.git.canCompare()
	dark := comparing && mygo.Theme.IsDark()
	timeout := 10 * time.Second
	if comparing {
		timeout = 55 * time.Second
	}
	d.runGit(timeout, func(ctx context.Context, projects gitproject.Client) func() {
		result, visual, err := readGitComparison(ctx, projects, repo, commit, change.Path, change.Staged, comparing, dark)
		return func() {
			d.scheduleGitRefresh()
			if err != nil {
				d.git.message = err.Error()
			} else {
				d.publishGitComparison(result, visual)
			}
		}
	})
}

func (d *Desktop) showGitDiff(result sdk.Difference) {
	if result.Properties != "" {
		result.After += "\n\n" + result.Properties
	}
	if result.Binary && result.Properties == "" {
		d.git.diff = nil
		d.git.message = "binary"
		return
	}
	if d.git.diff != nil && result == d.git.lastDiff {
		return
	}
	d.git.lastDiff = result
	d.git.diff = &editor.DiffState{
		Old: editor.NewBuffer(result.Before), New: editor.NewBuffer(result.After), Layout: d.git.layout,
	}
}

func (d *Desktop) loadCommitFiles() {
	commit := d.git.selectedCommit()
	d.git.commitFiles.setCommit(commit)
	d.git.file, d.git.staged = "", false
	d.git.changes, d.git.selected = nil, -1
	d.clearGitDiff()
	d.loadGit()
}

func (d *Desktop) gitPage(c *ui.Context, width, height float32) {
	x, y := workspaceInsets(width, height)
	gap := float32(6)
	headerHeight := workspaceTableHeaderHeight(c, height-2*y)
	compact := height-2*y < workspaceCompactHeight
	if compact {
		gap = 0
	}
	ui.Column(c.Key("git")).Fill().MinWidth(0).MinHeight(0).Padding(y, x).Gap(gap).Children(func() {
		if d.git.repository.ID == "" {
			d.gitProjectsPage(c, width-2*x, headerHeight, gap)
			return
		}
		if d.git.nextRefresh == nil && d.git.poll == nil && !d.git.busy && !d.git.write.open {
			d.scheduleGitRefresh()
		}
		d.gitRepositoryHeader(c, compact)
		if !compact {
			d.gitRepositoryTabs(c).FillWidth()
		}
		if !d.git.isSVN() || d.git.view == 1 && d.git.write.outcome.Operation != "" &&
			d.git.write.outcome.Operation != "commit" {
			d.gitWriteStatus(c)
		}
		ui.Split(c.Key("git-split"), &d.git.split, func() {
			ui.Column(c).Fill().MinWidth(0).MinHeight(0).Padding(0, 3, 0, 0).
				Children(func() { d.gitRepositoryList(c, headerHeight, compact, height-2*y < 370) })
		}, func() {
			ui.Column(c).Fill().MinWidth(0).MinHeight(0).Padding(0, 0, 0, 3).
				Children(func() { d.gitDiffPanel(c, headerHeight, compact) })
		}).Grow(1).FillWidth().MinWidth(0).MinHeight(0)
	})
	d.gitCommitDialog(c)
	d.svnSwitchDialog(c)
}

func (d *Desktop) gitRepositoryTabs(c *ui.Context) ui.Element {
	labels := [...]string{gitLabel(c, "changes"), gitLabel(c, "history")}
	colors := paletteColors(c)
	tabs := ui.TabsBase(c.Key("git-view"), &d.git.view, len(labels))
	return tabs.List.Gap(6).Disabled(d.git.write.running).Children(func() {
		for i, label := range labels {
			tab := tabs.Tab(i).Height(28).MinWidth(0).Shrink(1).Padding(0, 12).Center().Radius(4).Label(label)
			ink := colors.muted
			if i == d.git.view {
				tab.Background(colors.selected)
				ink = colors.text
			} else if tab.Hovered() {
				tab.Background(colors.hover)
				ink = colors.text
			}
			tab.Children(func() {
				ui.Text(c, label).SingleLine().MinWidth(0).TextColor(ink).Role(ui.RoleNone).PassThrough()
			})
		}
	}).OnChange(d.switchGitRepositoryTab)
}

func (d *Desktop) switchGitRepositoryTab() {
	d.git.file, d.git.staged = "", false
	d.clearGitDiff()
	d.git.selected, d.git.commit = -1, -1
	d.git.commitFiles.setCommit("")
	d.git.changes = nil
	d.git.svn.reloadHistory = true
	d.loadGit()
}

func (d *Desktop) gitRepositoryHeader(c *ui.Context, compact bool) {
	label := gitLabel(c, "project_list")
	disabled := d.git.write.running
	toolbar := ui.Row(c.Key("git-repository-header")).FillWidth().MinHeight(32).MinWidth(0).Shrink(0).
		Gap(6).AlignItems(ui.Center).Wrap().Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Label(gitLabel(c, "name"))
	if compact {
		toolbar.MinHeight(28)
	}
	toolbar.Children(func() {
		diagramToolbarButton(c, "git-projects-back", label, disabled).Padding(0, 8).Gap(8).
			Tooltip(label).OnClick(d.loadGitProjects).Children(func() {
			ink := diagramButtonInk(c, disabled)
			d.applicationIcon(c, "back", 14).Disabled(disabled).PassThrough()
			ui.Text(c, gitLabel(c, "projects")).SingleLine().TextColor(ink).Role(ui.RoleNone).PassThrough()
		})
		ui.Row(c).Basis(0).Grow(1).MinWidth(0).Clip().Height(28).
			Padding(0, 8).Gap(7).AlignItems(ui.Center).BorderWidth(0, 0, 0, 1).
			BorderColor(paletteColors(c).divider).Children(func() {
			d.applicationIcon(c, "git", 16)
			name := d.git.repository.Name
			if d.git.scope.Site != "" {
				name = d.git.scope.Site + " / " + d.git.scope.Workspace.Name + " / " + name
			}
			ui.Text(c, name).SingleLine().Bold().MinWidth(0).Tooltip(name)
			ui.Text(c, versionControlBackendName(d.git.repository.Backend)).SingleLine().TextColor(c.Theme().TextMuted)
			if !d.git.isSVN() {
				ui.Text(c, d.git.branch).SingleLine().TextColor(c.Theme().TextMuted).MinWidth(0).Tooltip(d.git.branch)
			}
		})
		if d.git.isSVN() {
			d.svnWorkingLocation(c)
		}
		if compact {
			d.gitRepositoryTabs(c).Basis(0).Grow(1).MinWidth(0).MaxWidth(18 * c.Theme().FontSize)
			if !d.git.isSVN() && d.git.view == 0 {
				d.gitWorktreeModeTabs(c)
			}
			if change := d.gitStageSelection(); !d.git.isSVN() && change.Path != "" {
				d.gitStageButton(c, change, d.git.busy || d.git.write.open || d.git.write.pending, false)
			}
		}
	})
}

func (d *Desktop) gitRepositoryList(c *ui.Context, headerHeight float32, compact, scrollFileChanges bool) {
	switch {
	case d.git.view == 0:
		d.gitFileChangesPane(c, headerHeight, compact, scrollFileChanges)
	case d.git.commit < 0:
		d.gitHistoryRows(c, headerHeight)
	default:
		ui.SplitVerticalPercent(c.Key("git-history-split"), &d.git.historySplit, func() {
			ui.Column(c).Fill().MinHeight(0).Padding(0, 0, 3, 0).
				Children(func() { d.gitHistoryRows(c, headerHeight) })
		}, func() {
			ui.Column(c).Fill().MinHeight(0).Padding(3, 0, 0, 0).Gap(4).Children(func() {
				d.gitCommitFilesPane(c, headerHeight)
			})
		}).Fill().MinHeight(0).SplitReset(56)
	}
}

func (d *Desktop) gitDiffPanel(c *ui.Context, headerHeight float32, compact bool) {
	colors := paletteColors(c)
	workspaceFrame(c, ui.Column(c.Key("git-diff-panel"))).Fill().Children(func() {
		if d.git.diff != nil || d.git.comparison != nil {
			old, updated := "index", "worktree"
			switch {
			case d.git.view == 1:
				old, updated = "parent_commit", "selected_commit"
			case d.git.staged:
				old, updated = "head", "index"
			}
			if d.git.isSVN() {
				old = "svn_base"
				if d.git.view == 1 {
					old, updated = "svn_previous_revision", "svn_selected_revision"
				}
			}
			comparison := gitLabel(c, old) + " → " + gitLabel(c, updated)
			ui.Row(c.Key("git-diff-file")).FillWidth().Height(headerHeight).Shrink(0).Padding(0, 8).Gap(8).
				AlignItems(ui.Center).Background(colors.raised).BorderWidth(0, 0, 1, 0).BorderColor(colors.divider).
				Children(func() {
					d.applicationIcon(c, "file", 16)
					pathLabel := d.git.file
					if d.git.view == 1 {
						for _, file := range d.git.commitFiles.changes {
							if file.Path == d.git.file && file.PreviousPath != "" {
								pathLabel = file.PreviousPath + " → " + file.Path
								break
							}
						}
					}
					ui.Text(c, pathLabel).SingleLine().Bold().Grow(1).MinWidth(0).Tooltip(pathLabel)
					d.gitComparisonToggle(c)
					if compact && !d.git.visualComparison() {
						ui.Text(c, comparison).SingleLine().MinWidth(0).TextColor(colors.muted).Tooltip(comparison)
					}
				})
			if d.git.visualComparison() {
				d.gitComparisonPictures(c, old, updated, headerHeight)
			} else {
				if !compact {
					ui.Text(c.Key("git-diff-snapshots"), comparison).FillWidth().SingleLine().MinWidth(0).
						Padding(2, 8).TextColor(colors.muted).Tooltip(comparison).
						BorderWidth(0, 0, 1, 0).BorderColor(colors.divider)
				}
				d.gitComparisonText(c, old, updated)
			}
			if d.git.message != "" {
				ui.Text(c, gitError(c, d.git.message, false)).Padding(4, 8).Wrap()
			}
			return
		}
		message := gitLabel(c, "choose_file")
		switch {
		case d.git.message == "binary":
			message = d.git.file + " · " + gitLabel(c, "binary")
		case d.git.message != "":
			message = gitError(c, d.git.message, false)
		case d.git.busy && d.git.file != "":
			message = d.git.file + " · " + gitLabel(c, "compare_loading")
		case d.git.busy && (d.git.view == 0 && len(d.git.changes) == 0 ||
			d.git.view == 1 && d.git.commitFiles.loading):
			message = gitLabel(c, "reading")
		case d.git.view == 0 && len(d.git.changes) == 0:
			message = gitLabel(c, "no_changes")
		case d.git.view == 1 && len(d.git.history) == 0:
			message = gitLabel(c, "no_commits")
		}
		ui.Text(c, message).Padding(8).Wrap().TextColor(colors.muted)
	})
}

func (d *Desktop) gitStageSelection() sdk.Change {
	if d.git.view == 0 && d.git.selected >= 0 && d.git.selected < len(d.git.changes) {
		return d.git.changes[d.git.selected]
	}
	return sdk.Change{}
}

func (d *Desktop) gitHistoryRows(c *ui.Context, headerHeight float32) {
	if d.git.commitList == nil {
		d.git.commitList = &ui.ListState{}
	}
	state := d.git.commitList
	history := d.git.history
	state.Selected = &d.git.commit
	state.RowHeight = max(29, c.Theme().FontSize+12)
	state.Key = func(row int) any { return history[row].Hash }
	state.NearEnd = 2
	state.EndReached = func(int) {
		if d.git.historyView.pageProblem == "" {
			d.moreGitHistory()
		}
	}
	columns := []ui.TableColumn{
		{Title: gitLabel(c, "subject"), ID: "subject", MinWidth: 120},
		{Title: gitLabel(c, "author"), ID: "author", Width: 100},
		{Title: gitLabel(c, "date"), ID: "date", Width: 90},
		{Title: gitLabel(c, "commit_oid"), ID: "commit", Width: 72},
	}
	graph := &d.git.historyView.graph
	if d.git.isSVN() {
		columns[3].Title = gitLabel(c, "svn_revision")
	}
	withGraph := d.git.historyView.revision != "" && !d.git.isSVN()
	if withGraph {
		columns[0].MinWidth = 210
		columns = append([]ui.TableColumn{{Title: gitLabel(c, "history_graph"), ID: "graph", Fixed: true,
			Width: graph.width()}}, columns...)
	}
	ui.Column(c.Key("git-history-panel")).FillWidth().Grow(1).MinHeight(0).Children(func() {
		if d.git.isSVN() {
			d.svnHistoryControl(c)
		} else {
			d.gitHistoryControls(c)
		}
		workspaceTableFrame(c, headerHeight).FillWidth().Grow(1).Children(func() {
			ui.Table(c.Key("git-commits"), state, columns, len(history), func(row, col int) {
				commit := history[row]
				if withGraph {
					if col == 0 {
						graph.draw(c, row)
						return
					}
					col--
					if col == 0 {
						d.gitHistorySubject(c, commit)
						return
					}
				}
				date := commit.Date
				if stamp, err := time.Parse(time.RFC3339, date); err == nil {
					date = stamp.Format("01-02 15:04")
				}
				values := [4]string{commit.Subject, commit.Author, date, commit.ShortOID}
				ui.Text(c, values[col]).SingleLine().Tooltip(values[col])
			}).FillWidth().Grow(1).MinHeight(0).OnChange(d.loadCommitFiles)
			if d.git.historyNext != "" {
				ui.Row(c).FillWidth().Padding(2, 8).Shrink(0).AlignItems(ui.Center).
					BorderWidth(1, 0, 0, 0).BorderColor(paletteColors(c).divider).Children(func() {
					label := gitLabel(c, "more")
					if problem := d.git.historyView.pageProblem; problem != "" {
						label = gitLabel(c, "history_retry")
						ui.Text(c, gitError(c, problem, false)).MinWidth(0).Grow(1).SingleLine()
					}
					iconSettingsButton(c.Key("git-history-more"), label, d.git.busy, d.moreGitHistory)
				})
			}
		})
	})
}
