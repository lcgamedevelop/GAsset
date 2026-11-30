package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

func TestTaskCenterShowsActiveWorkAndClearsFinishedRows(t *testing.T) {
	registry := tasks.New()
	d := &Desktop{runtime: &host.Runtime{Tasks: registry}}
	tester := ui.NewTester(d.taskCenter, 900, 600)
	tester.SetLocale("en")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scope := tasks.Scope{Workspace: "assets", Generation: "live", Name: "Studio Assets"}
	index := registry.Start(tasks.Spec{Scope: scope, Kind: "resource.scan", Phase: "indexing", Unit: "items"}, nil)
	index.Update("indexing", 2, 4)
	export := registry.Start(tasks.Spec{Scope: scope, Kind: "export.png", Target: "Scene.png", Phase: "rendering", Unit: "percent"}, cancel)
	export.Update("rendering", 32, 100)
	if tester.HasText("Export PNG") || len(registry.Snapshot()) != 2 {
		t.Fatal("task registration should be independent of the dialog")
	}

	d.tasks.show = true
	tester.Frame()
	for _, label := range []string{"Task", "Workspace or target", "Phase", "Progress", "Elapsed", "Actions",
		"Updating resource index", "Studio Assets", "Indexing", "2 / 4", "Export PNG", "32%", "00:00"} {
		if !tester.HasText(label) {
			t.Errorf("missing task table text %q", label)
		}
	}
	if err := tester.Click("Close"); err != nil || d.tasks.show {
		t.Fatalf("close Task Center: %v", err)
	}
	index.Update("indexing", 3, 4)
	d.tasks.show = true
	tester.Frame()
	tester.Advance(5500 * time.Millisecond)
	if !tester.HasText("3 / 4") || !tester.HasText("00:05") {
		t.Fatal("reopening did not show the original attempt's updated progress and elapsed time")
	}
	if err := tester.Click("Cancel task"); err != nil || ctx.Err() == nil {
		t.Fatalf("cancel export: %v", err)
	}
	tester.Frame()
	if !tester.HasText("Cancelling") {
		t.Fatal("the cancel request cleared the row before the worker stopped")
	}
	export.Finish()
	tester.Frame()
	if tester.HasText("Export PNG") || !tester.HasText("Updating resource index") {
		t.Fatal("finishing one owner changed another owner's task")
	}
	index.Finish()
	tester.Advance(250 * time.Millisecond)
	if len(registry.Snapshot()) != 0 || !tester.HasText("No active tasks") || tester.HasText("Updating resource index") {
		t.Fatal("finished work was retained in the live table")
	}
}
