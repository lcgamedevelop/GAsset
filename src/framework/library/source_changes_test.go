package library

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo"
)

func TestSourceChangeSubscriptionScopeAndCoalescing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session := &Session{Context: ctx, cancel: cancel, Workspace: Workspace{Roots: []Root{
		{ID: "primary", Path: t.TempDir()},
		{ID: "secondary", Path: t.TempDir()},
		{ID: "unmounted"},
	}}}
	for _, input := range []struct{ root, relative string }{
		{"primary", "../outside.mmd"}, {"primary", "."}, {"primary", "folder//graph.mmd"},
		{"unmounted", "graph.mmd"}, {"foreign", "graph.mmd"},
	} {
		if off, err := session.SubscribeSourceChanges(input.root, input.relative, func() {}); err == nil {
			off()
			t.Fatalf("accepted an invalid source subscription: %+v", input)
		}
	}

	var changes int
	off, err := session.SubscribeSourceChanges("primary", "folder/deep/graph.mmd", func() { changes++ })
	if err != nil {
		t.Fatal(err)
	}
	defer off()
	notify := func(root string, directories ...string) {
		events := make([]mygo.FileEvent, 0, len(directories))
		for _, directory := range directories {
			events = append(events, mygo.FileEvent{Op: mygo.FileHint, Path: directory, IsDir: true})
		}
		session.notifySourceChanges(root, events)
	}
	notify("secondary", ".")
	notify("primary", "folder/other", "folder/deeper", "folder/deep/children")
	if changes != 0 {
		t.Fatalf("unrelated source change delivered %d callbacks", changes)
	}
	notify("primary", "folder/deep", "folder", ".")
	if changes != 1 {
		t.Fatalf("coalesced batch delivered %d callbacks", changes)
	}
	notify("primary", "folder")
	notify("primary", ".")
	if changes != 3 {
		t.Fatalf("parent replacement and root overflow delivered %d total callbacks", changes)
	}
	off()
	notify("primary", ".")
	if changes != 3 {
		t.Fatal("disposed subscription received a later batch")
	}
	if _, err := session.SubscribeSourceChanges("primary", "graph.mmd", func() {
		t.Error("closed session delivered a callback")
	}); err != nil {
		t.Fatal(err)
	}
	session.StopAdmission()
	notify("primary", ".")
	if _, err := session.SubscribeSourceChanges("primary", "graph.mmd", func() {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed session accepted a subscription: %v", err)
	}
}
