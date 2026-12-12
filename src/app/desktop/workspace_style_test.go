package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestFilesWorkspaceToolbarAndFooterAtTerminalMinimum(t *testing.T) {
	workspace := library.Workspace{ID: "workspace", Name: "GAsset"}
	group := newFilePaneGroup(workspace.ID, library.ViewState{Mode: "Details"})
	d := &Desktop{
		settings:  library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}},
		filePanes: map[string]*filePaneGroup{workspace.ID: group},
	}
	pane := group.first()
	pane.rows = []library.Reference{{ID: 1, Name: "Files.txt"}}
	pane.entries = map[int64]library.Entry{1: {ID: 1, Name: "Files.txt"}}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		d.workspaceRegion(c, c.Theme(), width, height)
	}, 900, 440)
	toolbar, ok := tester.AccessByRole(ui.RoleToolbar, "Files")
	if !ok || toolbar.Bounds.X != workspaceInset || toolbar.Bounds.Y != workspaceInset {
		t.Fatalf("the Files path toolbar must start at the workspace inset: %+v", toolbar.Bounds)
	}
	d.terminal.visible, d.terminal.belowShare = true, 0.05
	tester.Frame()
	toolbar, _ = tester.AccessByRole(ui.RoleToolbar, "Files")
	row, rowFound := tester.Find("Files.txt")
	tasks, taskFound := tester.Find("Task Center")
	terminal, terminalFound := tester.Find("New Terminal Session")
	if toolbar.Bounds.Y != 0 || !rowFound || !taskFound || !terminalFound ||
		row.Y < toolbar.Bounds.Y+toolbar.Bounds.H || row.Y >= tasks.Y || tasks.Y+tasks.H > terminal.Y {
		t.Fatalf("short Files workspace clipped a control: toolbar %+v, row %+v, tasks %+v, terminal %+v",
			toolbar.Bounds, row, tasks, terminal)
	}
	if toolbar.Bounds.W != 900-2*workspaceInset {
		t.Fatalf("toolbar width %g does not account for the workspace inset", toolbar.Bounds.W)
	}
}

func TestGitWorkspaceKeepsBackAndProjectActionsAtTerminalMinimum(t *testing.T) {
	workspace := library.Workspace{ID: "workspace", Name: "GAsset"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	session := &library.Session{Workspace: workspace, Context: ctx}
	repository := gitproject.Registered{ID: "repo", Name: "GAsset", RelativePath: ".", Available: true}
	d := &Desktop{settings: library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}}}
	d.git.show, d.git.statusReady, d.git.branch, d.git.split = true, true, "main", 440
	d.git.scope.Session, d.git.repository = session, repository
	d.git.list = gitproject.List{Selected: repository.ID, Repositories: []gitproject.Registered{
		repository, {ID: "missing", Name: "Unavailable project", RelativePath: "missing", Error: "not_repository"},
	}}
	d.git.changes = []sdk.Change{{Path: "src/app.go", Status: "modified"}}
	d.git.file = d.git.changes[0].Path
	d.git.nextRefresh = time.NewTimer(time.Hour)
	t.Cleanup(func() { d.stopGitWork() })
	d.showGitDiff(sdk.Difference{Before: "old\n", After: "new\n"})
	d.terminal.visible, d.terminal.belowShare = true, 0.05
	var font float32 = 13
	tester := ui.NewTester(func(c *ui.Context) {
		theme := *c.Theme()
		theme.FontSize = font
		c.SetTheme(&theme)
		width, height := c.Size()
		d.workspaceRegion(c, &theme, width, height)
	}, 980, 540)
	beforeTerminal := func(label string, right bool) {
		t.Helper()
		control, ok := tester.Access(label)
		dock, dockFound := tester.Find("New Terminal Session")
		fits := control.Bounds.Y+control.Bounds.H <= dock.Y
		if right {
			fits = control.Bounds.X+control.Bounds.W <= dock.X
		}
		if !ok || !dockFound || control.Offscreen || control.Disabled || control.Bounds.W <= 0 || control.Bounds.H <= 0 || !fits {
			t.Errorf("%q should fit before the terminal: control %+v, terminal %+v", label, control, dock)
		}
	}
	for _, label := range []string{"Back to version control projects", "Stage"} {
		beforeTerminal(label, false)
	}
	font, d.status = 22, "Workspace status"
	tester.Frame()
	change, changeFound := tester.Find("src/app.go")
	diff, diffFound := tester.Find("Scroll diff")
	if !changeFound || !diffFound || change.H < font || diff.H < font ||
		change.X+change.W > diff.X || change.Y+change.H > diff.Y+diff.H {
		t.Fatalf("short Git workspace clipped the selected change or diff: change %+v, diff %+v", change, diff)
	}
	d.status = ""
	d.terminal.position, d.terminal.rightShare = preferences.TerminalRight, 0.05
	tester.Frame()
	for _, label := range []string{"Back to version control projects", "Commit history"} {
		beforeTerminal(label, true)
	}
	for _, view := range []int{0, 1} {
		d.git.view = view
		tester.Frame()
		if _, ok := tester.Access("Refresh Git data"); ok || hasExactGitCommitControl(tester) {
			t.Fatalf("repository view %d exposes a toolbar refresh or commit", view)
		}
	}
	d.git.view = 0
	tester.Frame()

	if !tester.HasText("Version Control") || !tester.HasText("Index → Worktree") {
		t.Fatal("the repository must show the visible return label and diff comparison")
	}
	if err := tester.Click("Back to version control projects"); err != nil {
		t.Fatal(err)
	}
	if d.git.repository.ID != "" {
		t.Fatal("the Git Projects return button did not leave the repository")
	}
	actions := "Project actions for Unavailable project"
	for _, label := range []string{"Add projects", "Retry", actions} {
		beforeTerminal(label, true)
	}
	if project, ok := tester.Access("Unavailable project"); !ok || !project.Disabled {
		t.Fatalf("unavailable repository should keep its disabled name: %+v", project)
	}
	previous := d.git.generation
	if err := tester.Click("Retry"); err != nil || d.git.generation == previous {
		t.Fatalf("unavailable repository Retry did not refresh the list: %v", err)
	}
	if err := tester.Click(actions); err != nil || !tester.HasText("Remove registration") {
		t.Fatalf("unavailable repository action menu did not open: %v", err)
	}
}

func hasExactGitCommitControl(tester *ui.Tester) bool {
	_, ok := tester.AccessByRole(ui.RoleButton, "Commit")
	return ok
}
