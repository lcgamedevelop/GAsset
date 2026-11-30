package tasks

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAttemptScopedStopAndCompletion(t *testing.T) {
	registry := New()
	var stops atomic.Int32
	spec := Spec{Kind: "sync.apply", Phase: "synchronizing", Control: "pause", Scope: Scope{Workspace: "A", Generation: "first"}}
	first := registry.Start(spec, func() {
		registry.Snapshot()
		stops.Add(1)
	})
	spec.Scope.Generation = "second"
	second := registry.Start(spec, func() { stops.Add(100) })
	first.Update("synchronizing", 3, 10)
	if registry.Stop(first.id, func(row Record) bool { return row.Scope.Generation == spec.Scope.Generation }) {
		t.Fatal("another generation stopped the task")
	}
	var requests sync.WaitGroup
	for range 4 {
		requests.Go(func() {
			if !registry.Stop(first.id, nil) {
				t.Error("an active stop request was rejected")
			}
		})
	}
	requests.Wait()
	rows := registry.Snapshot()
	firstRow := slices.IndexFunc(rows, func(row Record) bool { return row.ID == first.id })
	secondRow := slices.IndexFunc(rows, func(row Record) bool { return row.ID == second.id })
	if len(rows) != 2 || firstRow < 0 || secondRow < 0 || !rows[firstRow].Stopping ||
		rows[secondRow].Stopping || rows[firstRow].Done != 3 || stops.Load() != 1 {
		t.Fatalf("stop changed the lifecycle of active attempts: %+v", rows)
	}
	first.Finish()
	first.Update("synchronizing", 10, 10)
	if registry.Stop(first.id, nil) || stops.Load() != 1 {
		t.Fatal("a late stop reached a replacement attempt")
	}
	if rows := registry.Snapshot(); len(rows) != 1 || rows[0].ID != second.id || rows[0].Stopping {
		t.Fatalf("completion affected unrelated work: %+v", rows)
	}
	second.Finish()
	if len(registry.Snapshot()) != 0 {
		t.Fatal("finished attempts remained in the registry")
	}
}
