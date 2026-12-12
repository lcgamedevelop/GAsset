package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitFileChangesModesKeepTheSelectedVersionAndDraft(t *testing.T) {
	const file = "docs/design/changes.md"
	d := &Desktop{}
	d.git.repository = gitproject.Registered{ID: "repo"}
	d.git.branch, d.git.split, d.git.file, d.git.staged = "dev", 275, file, true
	d.git.changes = []sdk.Change{{Path: file, Status: "Modified"}, {Path: file, Status: "Added", Staged: true}}
	d.git.write.message = "Keep this draft"
	d.showGitDiff(sdk.Difference{Before: "head", After: "index"})
	diff := d.git.diff
	tester := ui.NewTester(func(c *ui.Context) { d.gitFileChangesPane(c, 30, false, false) }, 275, 600)
	worktree, staged := &d.git.fileChanges.sections[0], &d.git.fileChanges.sections[1]
	directory := gitFileKey{path: "docs/design", directory: true}
	root := gitFileKey{path: "docs", directory: true}
	if err := tester.Click("Tree"); err != nil {
		t.Fatal(err)
	}
	if worktree.tree.Open.Has(root) || !staged.tree.Open.Has(directory) || staged.treeCursor < 0 ||
		staged.tree.Item(staged.treeCursor).path != file || d.git.diff != diff {
		t.Fatal("switching to Tree must reveal only the selected staged path")
	}
	worktree.tree.Open.Add(root)
	worktree.tree.Open.Add(directory)
	tester.Frame()
	var stagedFolder ui.Rect
	for _, node := range tester.AccessAll() {
		if node.Role == ui.RoleTreeItem && node.Name == "design" && node.Bounds.Y > stagedFolder.Y {
			stagedFolder = node.Bounds
		}
	}
	if stagedFolder.H == 0 {
		t.Fatal("the staged folder disclosure is missing")
	}
	tester.ClickAt(stagedFolder.X+24, stagedFolder.Y+stagedFolder.H/2)
	if !worktree.tree.Open.Has(directory) || staged.fileVisible || d.git.diff != diff {
		t.Fatal("collapsing the staged directory changed the other tree or its retained comparison")
	}
	if err := tester.Click("changes.md"); err != nil {
		t.Fatal(err)
	}
	if d.git.file != file || d.git.staged {
		t.Fatal("selecting the visible worktree row did not choose the worktree version")
	}
	d.showGitDiff(sdk.Difference{Before: "index", After: "worktree"})
	diff = d.git.diff
	if err := tester.Click("List"); err != nil || worktree.listCursor != 0 || staged.listCursor != -1 || d.git.diff != diff {
		t.Fatalf("switching to List lost the selected worktree comparison: %v", err)
	}
	if err := tester.Click("Tree"); err != nil {
		t.Fatal(err)
	}
	if bounds, ok := tester.Find("Stage " + file); !ok || bounds.W < 20 || bounds.H < 20 {
		t.Fatalf("stage action is clipped in the compact tree: %+v", bounds)
	}
	if err := tester.Click("Stage " + file); err != nil {
		t.Fatal(err)
	}
	if !d.git.write.running || d.git.file != file || d.git.staged || d.git.diff != diff ||
		d.git.write.message != "Keep this draft" {
		t.Fatal("the Stage button selected another row or discarded the draft")
	}
	d.git.write.running = false
	d.publishGitFileStatus(sdk.RepositoryStatus{Branch: "dev", Changes: []sdk.Change{{Path: file, Status: "Added", Staged: true}}}, "")
	d.git.staged = true
	d.showGitDiff(sdk.Difference{Before: "head", After: "worktree"})
	diff = d.git.diff
	tester.Frame()
	if !staged.tree.Open.Has(directory) || staged.treeCursor < 0 || staged.tree.Item(staged.treeCursor).path != file ||
		len(worktree.changes) != 0 || d.git.write.message != "Keep this draft" {
		t.Fatal("a selected file moved to Staged without revealing it or retaining the draft")
	}
	generation := staged.tree.Generation
	staged.tree.Open.Remove(directory)
	tester.Frame()
	if staged.tree.Open.Has(directory) || staged.tree.Generation != generation || d.git.diff != diff {
		t.Fatal("a repaint reset the staged disclosure or comparison")
	}
}

func TestGitFileChangesTreeShowsAnEmptyReadOnlySection(t *testing.T) {
	d := &Desktop{}
	d.git.repository = gitproject.Registered{ID: "repo"}
	d.git.scope.ReadOnly = true
	d.git.split = 440
	d.git.file, d.git.changes = "README.md", []sdk.Change{{Path: "README.md", Status: "Modified"}}
	tester := ui.NewTester(func(c *ui.Context) { d.gitFileChangesPane(c, 30, false, false) }, 440, 550)
	tester.SetLocale("zh-Hans")
	if err := tester.Click("树形"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("未暂存") || !tester.HasText("已暂存") || tester.HasText("提交说明") {
		t.Fatal("read-only Tree did not show both headings or hid the wrong controls")
	}
	if err := tester.Click("暂存 README.md"); err != nil || d.git.write.running {
		t.Fatalf("read-only Tree must show the stage button and prevent the write: %v", err)
	}
	if err := tester.Click("列表"); err != nil {
		t.Fatal(err)
	}
	if node, ok := tester.AccessByRole(ui.RoleButton, "暂存 README.md"); !ok || !node.Disabled {
		t.Fatalf("the shared stage button was enabled on a read-only connection: %+v", node)
	}
}
