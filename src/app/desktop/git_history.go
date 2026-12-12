package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitHistoryView struct {
	ref         string
	revision    string
	plain       bool
	branches    sdk.GitBranches
	labels      map[string][]sdk.GitBranch
	duplicates  map[string]bool
	graph       gitHistoryGraph
	problem     string
	pageProblem string
	notice      string
}

func readDesktopGitHistory(ctx context.Context, client gitproject.Client, repository string, cached sdk.History,
	view gitHistoryView, supported bool) (sdk.History, sdk.GitBranches, string, bool, error) {
	plain := !supported || view.plain
	ref := view.ref
	if plain {
		ref = ""
	} else if ref == "" {
		ref = "HEAD"
	}
	branches := view.branches
	readCatalog := func() (sdk.GitBranches, error) {
		catalogCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return readGitBranches(catalogCtx, client, repository, branches)
	}
	if !plain && branches.Revision == "" {
		loaded, err := readCatalog()
		if err != nil {
			return sdk.History{}, branches, ref, false, err
		}
		branches = loaded
	}
	historyCtx := ctx
	if !plain {
		var cancel context.CancelFunc
		historyCtx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	read := func(ref string) (sdk.History, error) {
		if cached.Commits != nil {
			probe := 1
			latest, err := client.History(historyCtx, repository, "", &probe, ref)
			if err != nil {
				return sdk.History{}, err
			}
			if latest.Revision == cached.Revision && latest.Head == cached.Head {
				return cached, nil
			}
		}
		return client.History(historyCtx, repository, "", nil, ref)
	}
	page, err := read(ref)
	missing := errors.Is(err, sdk.GitBranchMissing) && ref != "" && ref != "HEAD"
	if missing {
		ref = "HEAD"
		page, err = read(ref)
	}
	if err == nil && !plain && page.BranchRevision != branches.Revision {
		branches, err = readCatalog()
		if err == nil && page.BranchRevision != branches.Revision {
			err = gitproject.ErrVersionConflict
		}
	}
	return page, branches, ref, missing, err
}

func readGitBranches(ctx context.Context, client gitproject.Client, repo string, cached sdk.GitBranches) (sdk.GitBranches, error) {
	limit := 100
	result, err := client.Branches(ctx, repo, "", &limit)
	if err != nil {
		return sdk.GitBranches{}, err
	}
	if result.Revision == cached.Revision {
		return cached, nil
	}
	for result.Cursor != "" {
		page, err := client.Branches(ctx, repo, result.Cursor, &limit)
		if err != nil {
			return sdk.GitBranches{}, err
		}
		if page.Revision != result.Revision || page.Cursor == result.Cursor {
			return sdk.GitBranches{}, gitproject.ErrVersionConflict
		}
		result.Branches = append(result.Branches, page.Branches...)
		result.Cursor = page.Cursor
	}
	return result, nil
}

func (g *gitState) publishHistoryBranches(branches sdk.GitBranches) {
	if branches.Revision == "" || branches.Revision == g.historyView.branches.Revision {
		return
	}
	labels := make(map[string][]sdk.GitBranch)
	seen := make(map[string]bool)
	duplicates := make(map[string]bool)
	for _, branch := range branches.Branches {
		labels[branch.TipOID] = append(labels[branch.TipOID], branch)
		if seen[branch.Name] {
			duplicates[branch.Name] = true
		}
		seen[branch.Name] = true
	}
	g.historyView.branches, g.historyView.labels, g.historyView.duplicates = branches, labels, duplicates
	g.branch = strings.TrimPrefix(branches.CheckedOutRef, "refs/heads/")
	if branches.HeadState == "detached" {
		g.branch = branches.HeadOID[:min(7, len(branches.HeadOID))]
	}
}

func (d *Desktop) selectGitHistoryRef(ref string, plain bool) {
	view := &d.git.historyView
	if (view.ref == ref && view.plain == plain && view.problem == "") || d.git.write.running {
		return
	}
	view.ref, view.plain, view.revision = ref, plain, ""
	view.graph, view.problem, view.pageProblem, view.notice = gitHistoryGraph{}, "", "", ""
	d.git.history, d.git.historyHead, d.git.historyNext, d.git.commitList = nil, "", "", nil
	d.git.commit, d.git.selected = -1, -1
	d.git.commitFiles.setCommit("")
	d.git.changes, d.git.file, d.git.staged = nil, "", false
	d.clearGitDiff()
	d.loadGit()
}

func (d *Desktop) gitHistoryControls(c *ui.Context) {
	if !d.git.scope.BranchHistory {
		return
	}
	view := &d.git.historyView
	current := gitLabel(c, "history_current_branch")
	if view.branches.HeadState == "detached" {
		current = gitLabel(c, "history_current_head")
	}
	all := gitLabel(c, "history_all_branches")
	selected := current
	switch {
	case view.plain:
		selected = gitLabel(c, "history_plain")
	case view.ref == "all":
		selected = all
	case view.ref != "" && view.ref != "HEAD":
		selected = strings.TrimPrefix(strings.TrimPrefix(view.ref, "refs/heads/"), "refs/remotes/")
		for _, branch := range view.branches.Branches {
			if branch.Ref == view.ref {
				selected = view.branchLabel(c, branch)
				break
			}
		}
	}
	ui.Row(c).FillWidth().Shrink(0).Gap(6).AlignItems(ui.Center).Padding(3, 4).Children(func() {
		ui.PopoverMenuButton(c.Key("git-history-branch"), selected, func(menu *ui.Menu) {
			if menu.Item(current).ID("HEAD").Checked(!view.plain && (view.ref == "" || view.ref == "HEAD")).Chosen() {
				d.selectGitHistoryRef("HEAD", false)
			}
			if menu.Item(all).ID("all").Checked(view.ref == "all").Chosen() {
				d.selectGitHistoryRef("all", false)
			}
			for _, group := range []string{"local", "remote"} {
				if !slices.ContainsFunc(view.branches.Branches, func(branch sdk.GitBranch) bool { return branch.Kind == group }) {
					continue
				}
				menu.Separator()
				menu.Item(gitLabel(c, "history_"+group+"_branches")).ID(group).Disabled(true)
				for _, branch := range view.branches.Branches {
					if branch.Kind == group && menu.Item(view.branchLabel(c, branch)).ID(branch.Ref).Checked(branch.Ref == view.ref).Chosen() {
						d.selectGitHistoryRef(branch.Ref, false)
					}
				}
			}
		}, ui.PopoverMenuButtonOptions{Panel: func(panel ui.Element) { panel.MinWidth(190).MaxHeight(325) }}).
			Label(gitLabel(c, "history_branch")).MinWidth(100).MaxWidth(250)
		if view.problem != "" {
			ui.Button(c.Key("git-history-retry"), gitLabel(c, "history_retry")).Disabled(d.git.busy).OnClick(d.loadGit)
		}
		if !view.plain && (view.problem != "" || view.pageProblem == string(sdk.GitHistoryLimit)) {
			ui.Button(c.Key("git-plain-history"), gitLabel(c, "history_plain")).OnClick(func() { d.selectGitHistoryRef("", true) })
		}
	})
	message := view.problem
	if message == "" {
		message = view.notice
	}
	if message != "" {
		ui.Text(c, gitError(c, message, false)).SingleLine().Tooltip(gitError(c, message, false)).Padding(2, 6)
	} else if len(d.git.history) == 0 {
		label := "no_commits"
		if d.git.busy {
			label = "reading"
		}
		ui.Text(c, gitLabel(c, label)).SingleLine().Padding(2, 6)
	}
}

func (v gitHistoryView) branchLabel(c *ui.Context, branch sdk.GitBranch) string {
	if v.duplicates[branch.Name] {
		return branch.Name + " (" + gitLabel(c, "history_"+branch.Kind+"_ref") + ")"
	}
	return branch.Name
}

func (d *Desktop) gitHistorySubject(c *ui.Context, commit sdk.Commit) {
	view := &d.git.historyView
	refs := view.labels[commit.OID]
	ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
		ui.Text(c, commit.Subject).SingleLine().MinWidth(24).Grow(1).Tooltip(commit.Subject)
		shown := 0
		if d.git.split >= 440 || len(refs) == 1 {
			shown = min(len(refs), 2)
		}
		for _, branch := range refs[:shown] {
			name := view.branchLabel(c, branch)
			ui.Text(c, name).SingleLine().MaxWidth(82).FontSize(c.Theme().FontSize-2).
				Padding(0, 3).Radius(3).Background(paletteColors(c).raised).Tooltip(name)
		}
		if shown < len(refs) {
			ui.PopoverMenuButton(c.Key("git-history-labels"), fmt.Sprintf("+%d", len(refs)-shown), func(menu *ui.Menu) {
				for _, branch := range refs {
					full := view.branchLabel(c, branch)
					menu.Item(full).ID(branch.Ref).Tooltip(full).Chosen()
				}
			}, ui.PopoverMenuButtonOptions{Panel: func(panel ui.Element) { panel.MinWidth(130).MaxHeight(300) }}).
				Label(gitLabel(c, "history_labels")).Shrink(0)
		}
	})
}
