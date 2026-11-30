package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitInlineCommitDraftAndRowActions(t *testing.T) {
	d := &Desktop{}
	d.git.repository = gitproject.Registered{Repository: gitproject.Repository{ID: "repo"}}
	d.git.branch, d.git.file, d.git.staged, d.git.statusReady = "dev", "current.txt", true, true
	d.git.changes = []sdk.Change{
		{Path: "other.txt", Status: "Modified"},
		{Path: "other.txt", Status: "Modified", Staged: true},
		{Path: "current.txt", Status: "Modified", Staged: true},
	}
	d.showGitDiff(sdk.Difference{Before: "one", After: "two"})
	diff := d.git.diff
	tester := ui.NewTester(func(c *ui.Context) {
		_, height := c.Size()
		d.gitFileChangesPane(c, 30, height < workspaceCompactHeight, height < 370)
	}, 455, 440)
	for _, label := range []string{"Stage other.txt", "Unstage other.txt"} {
		if node, ok := tester.Access(label); !ok || node.Disabled || node.Offscreen {
			t.Fatalf("file action %q is unavailable: %+v", label, node)
		}
	}
	if node, ok := tester.Access("Review and commit"); !ok || !node.Disabled {
		t.Fatalf("blank draft enabled review: %+v", node)
	}
	if err := tester.Click("Commit message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("Subject")
	tester.Key(0, ui.KeyEnter)
	tester.Type("Body")
	if d.git.write.message != "Subject\nBody" {
		t.Fatalf("draft was not multiline: %q", d.git.write.message)
	}
	if node, ok := tester.Access("Review and commit"); !ok || node.Disabled {
		t.Fatalf("staged changes and valid draft did not enable review: %+v", node)
	}
	tester.SetSize(410, 125)
	d.focusGitCommitDraft()
	tester.Frame()
	if editor, ok := tester.Access("Commit message"); !ok || !editor.Focused || editor.Offscreen {
		t.Fatalf("compact pane did not reveal the editor: %+v", editor)
	}
	tester.SetSize(455, 440)
	if err := tester.Click("Stage other.txt"); err != nil {
		t.Fatal(err)
	}
	if d.git.file != "current.txt" || !d.git.staged || d.git.diff != diff {
		t.Fatal("stage action selected another file or cleared its diff")
	}
}

func TestGitCommitReceiptClearsOnlyItsSubmittedDraft(t *testing.T) {
	state := gitWriteState{message: "Subject\nBody", requestID: "request", submittedMessage: "Subject\nBody",
		open: true, pending: true, review: sdk.CommitReview{CanCommit: true}}
	if state.acceptCommitReceipt(sdk.CommitReceipt{RequestID: "other", Effects: "committed"}, true) || state.message == "" {
		t.Fatal("an unrelated receipt cleared the draft")
	}
	unknown := sdk.CommitReceipt{RequestID: "request", Effects: "unknown"}
	if state.acceptCommitReceipt(unknown, false) || !state.pending || canConfirmGitCommit(&state, false) {
		t.Fatal("confirmation was available with an uncertain outcome")
	}
	receipt := sdk.CommitReceipt{RequestID: "request", Effects: "committed"}
	if !state.acceptCommitReceipt(receipt, true) || state.message != "" || state.open || state.pending {
		t.Fatalf("the successful recovered receipt did not finish its draft: %+v", state)
	}
	state.message, state.submittedMessage = "New draft", "Older draft"
	if !state.acceptCommitReceipt(receipt, true) || state.message != "New draft" {
		t.Fatal("receipt removed a newer draft")
	}
	state.submittedMessage, state.pending = "New draft", true
	if !state.acceptCommitReceipt(sdk.CommitReceipt{RequestID: "request", Effects: "partial"}, true) ||
		state.message != "New draft" || state.pending {
		t.Fatal("partial result cleared the draft or left the request pending")
	}
}
