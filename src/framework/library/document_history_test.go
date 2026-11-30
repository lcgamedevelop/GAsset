package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDocumentHistoryOrderAndScopeAcrossMountChanges(t *testing.T) {
	database := filepath.Join(t.TempDir(), "history.sqlite")
	root := Root{ID: "docs", Path: t.TempDir()}
	const document = "document-100.mmd"
	kinds := map[string]string{"mind-maps": "mindmap", "class-diagrams": "class", "artboards": "artboard"}
	open := func(root Root) *Session {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		catalog, err := OpenCatalog(ctx, database)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		session := &Session{Catalog: catalog, Workspace: Workspace{Roots: []Root{root}}, Context: ctx, cancel: cancel}
		t.Cleanup(func() { _ = session.Close() })
		if err := catalog.configureMounts(ctx, session.Workspace.Roots); err != nil {
			t.Fatal(err)
		}
		return session
	}
	record := func(s *Session, provider, name, block string, opened time.Time) <-chan error {
		t.Helper()
		done := make(chan error, 1)
		entry := Entry{ID: 1, RootID: root.ID, Relative: name}
		if err := s.RecordDocumentOpen(provider, entry, block, "rev", opened, func(err error) { done <- err }); err != nil {
			t.Fatal(err)
		}
		return done
	}
	recent := func(s *Session, provider string, limit, want int) []DocumentHistoryEntry {
		t.Helper()
		rows, err := s.RecentDocumentHistory(t.Context(), provider, kinds[provider], limit)
		if err != nil || len(rows) != want {
			t.Fatalf("history %s: got %d rows, want %d (%v)", provider, len(rows), want, err)
		}
		return rows
	}
	write := func(root Root) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root.Path, document), []byte("source"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(root)
	first := open(root)
	mindMap := func(string) FileType { return FileType{Provider: "mind-maps", ID: "mindmap"} }
	if err := first.Catalog.Scan(t.Context(), root, ".", mindMap); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(100, 0)
	for i := range 101 {
		if err := <-record(first, "mind-maps", fmt.Sprintf("document-%03d.mmd", i), "", base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	saved := record(first, "mind-maps", document, "newer", base.Add(5*time.Hour))
	older := record(first, "mind-maps", document, "earlier", base.Add(time.Hour))
	other := record(first, "class-diagrams", document, "", base)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	for _, completed := range []<-chan error{saved, older, other} {
		if err := <-completed; err != nil {
			t.Fatal(err)
		}
	}
	current := open(root)
	rows := recent(current, "mind-maps", 100, 100)
	latest := rows[0]
	if latest.Path != document || latest.BlockID != "newer" || latest.State != DocumentAvailable ||
		latest.SourceRevision != "rev" || rows[99].Path != "document-001.mmd" {
		t.Fatalf("unexpected history order or entry: %+v", latest)
	}
	recent(current, "mind-maps", 2, 2)
	recent(current, "mind-maps", 101, 101)
	recent(current, "class-diagrams", 100, 1)
	recent(current, "artboards", 100, 0)
	if _, _, err := current.ResolveDocumentHistory(t.Context(), "class-diagrams", "class", latest.ID); !errors.Is(err, ErrDocumentHistoryUnavailable) {
		t.Fatalf("a history ID opened for another provider: %v", err)
	}
	if _, entry, err := current.ResolveDocumentHistory(t.Context(), "mind-maps", "mindmap", latest.ID); err != nil || entry.Relative != document {
		t.Fatalf("resolve: %+v (%v)", entry, err)
	}
	if err := os.Remove(filepath.Join(root.Path, document)); err != nil {
		t.Fatal(err)
	}
	if state := recent(current, "mind-maps", 1, 1)[0].State; state != DocumentMissing {
		t.Fatalf("removed source appears as %s", state)
	}
	if _, _, err := current.ResolveDocumentHistory(t.Context(), "mind-maps", "mindmap", latest.ID); !errors.Is(err, ErrDocumentHistoryUnavailable) {
		t.Fatalf("missing source could reopen: %v", err)
	}
	if err := current.Catalog.Scan(t.Context(), root, ".", mindMap); err != nil {
		t.Fatal(err)
	}
	write(root)
	if state := recent(current, "mind-maps", 1, 1)[0].State; state != DocumentUnavailable {
		t.Fatalf("source pending indexing appears as %s", state)
	}
	if err := current.Catalog.Scan(t.Context(), root, ".", mindMap); err != nil {
		t.Fatal(err)
	}
	if state := recent(current, "mind-maps", 1, 1)[0].State; state != DocumentAvailable {
		t.Fatalf("restored source appears as %s", state)
	}
	classDiagram := func(string) FileType { return FileType{Provider: "class-diagrams", ID: "class"} }
	if err := current.Catalog.Scan(t.Context(), root, ".", classDiagram); err != nil {
		t.Fatal(err)
	}
	if state := recent(current, "mind-maps", 1, 1)[0].State; state != DocumentUnavailable {
		t.Fatalf("reclassified source appears as %s", state)
	}
	if _, _, err := current.ResolveDocumentHistory(t.Context(), "mind-maps", "mindmap", latest.ID); !errors.Is(err, ErrDocumentHistoryUnavailable) {
		t.Fatalf("history reopened a reclassified source: %v", err)
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	rebound := Root{ID: root.ID, Path: t.TempDir()}
	write(rebound)
	current = open(rebound)
	if err := current.Catalog.Scan(t.Context(), rebound, ".", mindMap); err != nil {
		t.Fatal(err)
	}
	if state := recent(current, "mind-maps", 1, 1)[0].State; state != DocumentUnavailable {
		t.Fatalf("original mount entry appears as %s after rebinding", state)
	}
	if _, _, err := current.ResolveDocumentHistory(t.Context(), "mind-maps", "mindmap", latest.ID); !errors.Is(err, ErrDocumentHistoryUnavailable) {
		t.Fatalf("old entry reopened a file on the rebound mount: %v", err)
	}
}
