package library

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

func TestSessionScanPublishesAWorkspaceTaskAndKeepsTheCatalog(t *testing.T) {
	root := Root{ID: "assets", Name: "Assets", Path: t.TempDir()}
	if err := os.WriteFile(filepath.Join(root.Path, "scene.txt"), []byte("scene"), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := tasks.New()
	ctx, cancel := context.WithTimeout(tasks.WithRegistry(t.Context(), registry), 5*time.Second)
	defer cancel()
	entered, resume := make(chan struct{}), make(chan struct{})
	var classifyOnce, resumeOnce sync.Once
	release := func() { resumeOnce.Do(func() { close(resume) }) }
	workspace := Workspace{ID: "studio", Name: "Studio", Roots: []Root{root}}
	session, err := OpenSession(ctx, t.TempDir(), workspace, func(path string) FileType {
		classifyOnce.Do(func() {
			close(entered)
			<-resume
		})
		return UnregisteredType(path)
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	defer release()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if rows := registry.Snapshot(); len(rows) != 1 || rows[0].Scope != session.TaskScope() ||
		rows[0].Kind != "resource.scan" || rows[0].Phase != "indexing" || rows[0].Total != 1 {
		t.Fatalf("scan did not register its active scope and progress: %+v", rows)
	}
	release()
	for len(registry.Snapshot()) != 0 {
		select {
		case <-ctx.Done():
			t.Fatal("scan kept an active row after completing")
		case <-time.After(5 * time.Millisecond):
		}
	}
	entries, err := session.Catalog.List(ctx, Query{RootID: root.ID})
	if err != nil || len(entries) != 1 || entries[0].Name != "scene.txt" {
		t.Fatalf("the completed scan did not keep its catalog result: %+v (%v)", entries, err)
	}
}
