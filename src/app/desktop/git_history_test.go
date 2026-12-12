package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitHistoryGraphContinuesAndKeepsSelectedCommit(t *testing.T) {
	d := &Desktop{}
	d.git.view, d.git.commit, d.git.split = 1, -1, 520
	d.git.scope.BranchHistory = true
	merge := sdk.Commit{Hash: "merge", OID: "merge", Subject: "Merge topic", ParentOIDs: []string{"active", "topic"}}
	active := sdk.Commit{Hash: "active", OID: "active", Subject: "Active", ParentOIDs: []string{"root"}}
	topic := sdk.Commit{Hash: "topic", OID: "topic", Subject: "Topic", ParentOIDs: []string{"root"}}
	root := sdk.Commit{Hash: "root", OID: "root", Subject: "Root"}
	page := sdk.History{Revision: "snapshot", Head: "merge", Cursor: "older", Commits: []sdk.Commit{merge, active}}
	d.git.publishHistoryBranches(sdk.GitBranches{Revision: "branches", HeadState: "attached", CheckedOutRef: "refs/heads/dev",
		Branches: []sdk.GitBranch{{Name: "dev", TipOID: merge.OID}, {Name: "origin/dev", TipOID: merge.OID}}})
	d.setGitHistory(page, merge.OID)
	g := &d.git.historyView.graph
	forkLane := g.targets[topic.OID]
	if forkLane == g.rows[0].lane || len(g.rows[0].forks) != 1 || g.lanes[forkLane][0].last != -1 {
		t.Fatalf("expected a fork continuing past page one: %+v", g)
	}

	page.Commits = append(page.Commits, topic, root)
	page.Cursor = ""
	d.setGitHistory(page, d.git.selectedCommit())
	if len(g.targets) != 0 || g.rows[2].lane != forkLane || g.lanes[forkLane][0].last != 5 ||
		len(g.rows[2].forks) != 1 || d.git.selectedCommit() != merge.OID {
		t.Fatalf("merged lane or selection was lost across pages: %+v, %q", g, d.git.selectedCommit())
	}
	tester := ui.NewTester(func(c *ui.Context) { d.gitHistoryRows(c, 32) }, 580, 360)
	for _, text := range []string{"Current branch", "Graph", "Merge topic", "dev", "origin/dev"} {
		if !tester.HasText(text) {
			t.Errorf("missing history text %q", text)
		}
	}
	d.git.split = 330
	tester.SetSize(330, 360)
	if node, ok := tester.Access("Branch labels"); !ok || node.Disabled || node.Offscreen || !node.Focusable || node.Bounds.X+node.Bounds.W > 330 {
		t.Fatalf("compact branch label overflow is not reachable: %+v", node)
	}
	if err := tester.Click("Branch labels"); err != nil || !tester.HasText("origin/dev") {
		t.Fatalf("compact branch label menu did not expose the full remote name: %v", err)
	}
}
