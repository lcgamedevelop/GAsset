package library

import (
	"reflect"
	"testing"
)

func TestWorkspacePaneLayoutRoundTripAndMountChanges(t *testing.T) {
	state := t.TempDir()
	store, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	primary, err := store.Add("Primary", []string{t.TempDir(), t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Add("Other", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	left := ViewState{RootID: primary.Roots[1].ID, Directory: "nested/alpha", Mode: "Columns"}
	grid := ViewState{RootID: primary.Roots[0].ID, Directory: "nested/bravo", Mode: "Grid"}
	tree := ViewState{RootID: other.Roots[0].ID, Directory: "nested/charlie", Mode: "Tree"}
	layout := WorkspacePaneLayout{Focused: "pane-3", NextID: 3,
		Root: PaneLayoutNode{ID: "split-pane-2", Direction: "right", Ratio: 0.42,
			First: &PaneLayoutNode{ID: "pane-1", WorkspaceID: primary.ID, View: left},
			Second: &PaneLayoutNode{ID: "split-pane-3", Direction: "down", Ratio: 0.64,
				First:  &PaneLayoutNode{ID: "pane-2", WorkspaceID: primary.ID, View: grid},
				Second: &PaneLayoutNode{ID: "pane-3", WorkspaceID: other.ID, View: tree},
			},
		},
	}
	if err := store.SavePaneLayout(primary.ID, layout); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := reopened.Snapshot()
	if got := snapshot.PaneLayouts[primary.ID]; !reflect.DeepEqual(got, layout) || snapshot.Views[primary.ID] != left {
		t.Fatalf("saved pane layout differs: %+v", got)
	}
	layout.Root.First.View.Directory = "changed by caller"
	snapshot.PaneLayouts[primary.ID].Root.Second.First.View.Directory = "changed by snapshot reader"
	if got := store.Snapshot().PaneLayouts[primary.ID].Root.First.View; got != left {
		t.Fatalf("layout did not own its inputs: %+v", got)
	}
	removed := t.TempDir()
	if _, err := reopened.ChangeMount(t.Context(), primary, MountChange{RootID: left.RootID, Path: removed}); err != nil {
		t.Fatal(err)
	}
	bound := reopened.Snapshot().PaneLayouts[primary.ID]
	if got := bound.Root.First.View; got.RootID != left.RootID || got.Directory != "." || got.Mode != left.Mode {
		t.Fatalf("rebind did not reset the affected pane: %+v", got)
	}
	if bound.Root.Second.First.View != grid || bound.Root.Second.Second.View != tree {
		t.Fatalf("unrelated panes changed: %+v", bound.Root.Second)
	}
	if err := reopened.Remove(other.ID); err != nil {
		t.Fatal(err)
	}
	final, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	root := final.Snapshot().PaneLayouts[primary.ID]
	if leaf := root.Root.Second.Second; leaf.WorkspaceID != primary.ID || leaf.View != root.Root.First.View {
		t.Fatalf("removed workspace left a stale pane: %+v", leaf)
	}
}

func TestPaneLayoutValidatesEntireTreeBeforeSaving(t *testing.T) {
	state := t.TempDir()
	store, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := store.Add("Sample", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	view := ViewState{RootID: workspace.Roots[0].ID, Directory: ".", Mode: "Grid"}
	if err := store.SaveView(workspace.ID, view); err != nil {
		t.Fatal(err)
	}
	old, err := OpenWorkspaces(state)
	if err != nil || len(old.Snapshot().PaneLayouts) != 0 || old.Snapshot().Views[workspace.ID] != view {
		t.Fatalf("existing single-pane profile failed: %v", err)
	}
	valid := WorkspacePaneLayout{Focused: "pane-1", NextID: 2,
		Root: PaneLayoutNode{ID: "split-pane-2", Direction: "down", Ratio: 0.55,
			First:  &PaneLayoutNode{ID: "pane-1", View: view},
			Second: &PaneLayoutNode{ID: "pane-2", View: view},
		},
	}
	if err := store.SavePaneLayout(workspace.ID, valid); err != nil {
		t.Fatal(err)
	}
	if valid.Root.First.WorkspaceID != "" {
		t.Fatalf("save mutated the caller's pane tree: %+v", valid.Root)
	}
	before := store.Snapshot()
	for _, mutate := range []func(*WorkspacePaneLayout){
		func(layout *WorkspacePaneLayout) { layout.Root.Second.View.Directory = "../outside" },
		func(layout *WorkspacePaneLayout) { layout.Root.Second.ID = layout.Root.First.ID },
		func(layout *WorkspacePaneLayout) { layout.Root.Second = &layout.Root },
		func(layout *WorkspacePaneLayout) { layout.Root.Ratio = 1 },
		func(layout *WorkspacePaneLayout) { layout.Focused = layout.Root.ID },
	} {
		invalid := valid
		invalid.Root = clonePaneNode(valid.Root)
		mutate(&invalid)
		if err := store.SavePaneLayout(workspace.ID, invalid); err == nil {
			t.Fatal("saved invalid pane state")
		}
	}
	if got := store.Snapshot(); !reflect.DeepEqual(got, before) {
		t.Fatalf("invalid save changed workspace state: %+v", got)
	}
}
