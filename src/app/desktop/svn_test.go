package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestSVNChangesSelectTargetsAndKeepCommitInFileChanges(t *testing.T) {
	d := &Desktop{}
	d.git.show, d.git.statusReady, d.git.split = true, true, 510
	d.git.repository = gitproject.Registered{ID: "art", Name: "Art Assets", Backend: gitproject.SVN, Available: true}
	d.git.scope.svn = svnCapabilities{available: true, commit: true, add: true, update: true, switchLocation: true}
	d.git.nextRefresh = time.NewTimer(time.Hour)
	t.Cleanup(d.stopGitWork)
	d.git.restoreSVNDraft()
	d.git.write.message = "Adjust two assets"
	status := sdk.RepositoryStatus{
		SVN: &sdk.SvnLocation{Location: "trunk", RevisionState: "uniform", WorkingRevision: "21", StatusRevision: "observed"},
		Changes: []sdk.Change{
			{Path: "assets/oak.txt", Status: "modified", SVN: &sdk.SvnChange{Selectable: true}},
			{Path: "assets/retired", Status: "deleted", SVN: &sdk.SvnChange{Selectable: true, Subtree: true}},
			{Path: "assets/pine.png", Status: "unversioned", SVN: &sdk.SvnChange{Addable: true}},
		},
	}
	d.publishGitFileStatus(status, "")
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		d.gitPage(c, width, height)
	}, 1080, 660)
	tester.SetLocale("en")
	button, found := tester.Access("Review and commit")
	if !found || !button.Disabled {
		t.Fatalf("empty SVN selection enabled review: %+v", button)
	}
	if err := tester.Click("assets/oak.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Include subtree"); err != nil {
		t.Fatal(err)
	}
	targets := d.git.svnTargets()
	if len(targets) != 2 || targets[0].Path != "assets/oak.txt" || !targets[1].Subtree {
		t.Fatalf("incorrect SVN selection: %+v", targets)
	}
	button, _ = tester.Access("Review and commit")
	add, addFound := tester.Access("Add")
	if button.Disabled || !addFound || button.Bounds.Y <= add.Bounds.Y {
		t.Fatalf("SVN commit footer or Add control is misplaced: %+v, %+v", button, add)
	}
	if tester.HasText("Stage") || tester.HasText("Unstage") {
		t.Fatal("SVN rendered Git index actions")
	}
	status.Changes[0] = sdk.Change{Path: "assets/oak.txt", Status: "conflicted", SVN: &sdk.SvnChange{Problem: "svn_conflict"}}
	d.publishGitFileStatus(status, "")
	if selection := d.git.svnTargets(); len(selection) != 1 || selection[0].Path != "assets/retired" {
		t.Fatalf("conflict refresh replaced an eligible selection: %+v", selection)
	}
	d.git.view = 1
	tester.Frame()
	if _, found := tester.Access("Review and commit"); found || !tester.HasText("History location") {
		t.Fatal("SVN history exposed the commit form or omitted its location filter")
	}
	d.git.view, d.git.scope.svn = 0, svnCapabilities{available: true}
	tester.Frame()
	if _, found := tester.Access("Review and commit"); found || !tester.HasText("Read-only access") {
		t.Fatal("read-only SVN view exposed the commit form")
	}
}
