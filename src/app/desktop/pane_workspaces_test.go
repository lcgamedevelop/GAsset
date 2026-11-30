package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestPaneScopeKeepsOtherBrowserAndRetiresOldView(t *testing.T) {
	first := library.Workspace{ID: "first", Roots: []library.Root{{ID: "root", Path: "/first"}}}
	second := library.Workspace{ID: "second", Roots: []library.Root{{ID: "root", Path: "/second"}}}
	place := library.ViewState{RootID: "root", Directory: ".", Mode: "Details"}
	group := newFilePaneGroup(first.ID, place)
	left := group.first()
	id, ok := group.layout.split(left.paneID, paneSplitRight)
	if !ok {
		t.Fatal("split failed")
	}
	right := newFileBrowser(id, first.ID, place)
	group.browsers[id] = right
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	right.cancel = cancel
	ready := func(workspace library.Workspace) *sessionOpen {
		done := make(chan struct{})
		close(done)
		return &sessionOpen{done: done, value: &library.Session{Workspace: workspace, Context: context.Background()}}
	}
	d := Desktop{
		settings:  library.Settings{Active: first.ID, Views: map[string]library.ViewState{second.ID: place}},
		filePanes: map[string]*filePaneGroup{first.ID: group}, focused: right,
		sessions: map[string]*sessionOpen{first.ID: ready(first), second.ID: ready(second)},
	}
	updated := d.replacePaneWorkspace(group, right, second)
	if ctx.Err() == nil || d.isCurrentPane(right) || d.paneSession(right) != nil {
		t.Fatal("old browser still admits work")
	}
	if d.browser() != updated || group.first() != left || updated.paneID != right.paneID || d.settings.Active != first.ID {
		t.Fatal("workspace change disturbed the home layout or focus")
	}
	for _, expected := range []struct {
		pane *browser
		path string
	}{{left, "/first"}, {updated, "/second"}} {
		root, ok := d.paneRoot(expected.pane, "root")
		if !ok || root.Path != expected.path {
			t.Fatalf("root = %+v, want %s", root, expected.path)
		}
	}
}

func TestPaneWorkspaceOpenFailurePreservesCurrentView(t *testing.T) {
	base := newFilePaneGroup("first", library.ViewState{RootID: "one", Directory: ".", Mode: "Details"})
	pane := base.first()
	pane.pendingWorkspace = "foreign"
	done := make(chan struct{})
	close(done)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	failed := &sessionOpen{done: done, cancel: cancel, err: errors.New("catalog could not open")}
	d := Desktop{
		settings: library.Settings{Active: "first"}, filePanes: map[string]*filePaneGroup{"first": base},
		sessions: map[string]*sessionOpen{"foreign": failed},
	}
	d.showSession("foreign", failed)
	if d.browser() != pane || pane.workspaceID != "first" || pane.pendingWorkspace != "" || d.sessions["foreign"] != nil {
		t.Fatal("failed target displaced the current pane or prevented retry")
	}
	if d.status != failed.err.Error() {
		t.Fatalf("status = %q", d.status)
	}
}
