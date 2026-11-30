package desktop

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitCommitFileModeKeepsComparisonAndRevealsPath(t *testing.T) {
	d := &Desktop{}
	d.git.split = 320
	d.git.file = "src/app/git.go"
	d.showGitDiff(sdk.Difference{Before: "old\n", After: "new\n"})
	diff := d.git.diff
	view := &d.git.commitFiles
	view.begin("commit")
	changes := []sdk.Change{
		{Path: "docs/git.go", Status: "Changed"},
		{Path: d.git.file, Status: "Changed"},
		{Path: "README.md", Status: "Changed"},
		{Path: "old/name => new/name", Status: "Changed"},
	}
	for i := range 30 {
		changes = append(changes, sdk.Change{Path: fmt.Sprintf("src/app/item-%02d.txt", i), Status: "Changed"})
	}
	view.publish("commit", changes)
	view.setMode(d.git.file)
	tester := ui.NewTester(func(c *ui.Context) { d.gitCommitFilesPane(c, 30) }, 320, 280)
	if !tester.HasText(d.git.file) || view.listCursor != 1 {
		t.Fatal("list did not show the exact selected path")
	}
	if err := tester.Click("Tree"); err != nil {
		t.Fatal(err)
	}
	if view.mode != gitCommitFilesTree || view.treeCursor < 0 || view.tree.Item(view.treeCursor).path != d.git.file ||
		!slices.Contains(view.roots, gitCommitFileKey{path: "old/name => new/name"}) || d.git.diff != diff {
		t.Fatalf("tree selection or comparison changed: %+v", view)
	}
	view.tree.Open.Remove(gitCommitFileKey{path: "src/app", directory: true})
	tester.Frame()
	if d.git.diff != diff || view.fileVisible {
		t.Fatal("collapsing the file's ancestor changed its comparison")
	}
	view.tree.Open.Add(gitCommitFileKey{path: "src/app", directory: true})
	tester.Frame()
	if view.treeCursor < 0 || view.tree.Item(view.treeCursor).path != d.git.file || d.git.diff != diff {
		t.Fatal("reopening the folder did not restore the selected file")
	}
	if err := tester.Click("List"); err != nil || view.listCursor != 1 || d.git.diff != diff {
		t.Fatalf("list switch lost the comparison: %v", err)
	}
	if err := tester.Click("Tree"); err != nil {
		t.Fatal(err)
	}
	target := view.treeCursor
	view.tree.List.ScrollIntoView(view.tree.Rows() - 1)
	tester.Frame()
	first, _ := view.tree.List.Visible()
	if target >= first {
		t.Fatal("fixture did not move the selected file offscreen")
	}
	if err := tester.Click("List"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Tree"); err != nil {
		t.Fatal(err)
	}
	first, last := view.tree.List.Visible()
	if target < first || target > last || view.treeCursor != target || d.git.diff != diff {
		t.Fatalf("re-entering Tree did not reveal the selected file: row %d, visible %d–%d", target, first, last)
	}
	tester.SetLocale("zh-Hans")
	if !tester.HasText("已变更") {
		t.Fatal("commit file status was not localized")
	}
	for _, label := range []string{"树形", "列表"} {
		node, ok := tester.AccessByRole(ui.RoleTab, label)
		if !ok || node.Offscreen || !node.Focusable {
			t.Fatalf("compact mode tab is unavailable: %+v", node)
		}
	}
}

func TestGitCommitFileReadsAreScopedToTheSelectedCommit(t *testing.T) {
	var v gitCommitFilesView
	v.begin("first")
	v.setCommit("second")
	v.begin("second")
	v.publish("first", []sdk.Change{{Path: "stale"}})
	v.fail("first", errors.New("stale failure"))
	if !v.loading || v.ready || v.problem != "" || len(v.changes) != 0 {
		t.Fatalf("stale result reached a new commit: %+v", v)
	}
	v.publish("second", []sdk.Change{{Path: "second"}})
	v.begin("second")
	v.fail("second", errors.New("refresh failed"))
	if !v.ready || len(v.changes) != 1 || v.problem == "" {
		t.Fatalf("failed refresh lost the known files: %+v", v)
	}
}
