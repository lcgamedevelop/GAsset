package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestSupersededScanRetainsItsOriginalScope(t *testing.T) {
	catalog, root := catalogFixture(t)
	entered, resume, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	go func() {
		result <- catalog.Scan(t.Context(), root, ".", func(path string) FileType {
			once.Do(func() { close(entered); <-resume })
			return UnregisteredType(path)
		})
	}()
	<-entered
	if err := catalog.Invalidate(t.Context(), root.ID, "small"); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := <-result; !errors.Is(err, errScanSuperseded) {
		t.Fatalf("superseded scan returned %v", err)
	}
	session := &Session{Context: t.Context(), Catalog: catalog, refresh: make(chan struct{}, 1), pending: make(map[Root]map[string]bool)}
	session.queueScan(root, "small", false)
	session.queueScan(root, ".", false)
	pending := session.takeScans()[root]
	if len(pending) != 1 || !pending["."] {
		t.Fatalf("lost original full scan scope: %v", pending)
	}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	entries, err := catalog.List(t.Context(), Query{RootID: root.ID})
	if err != nil || len(entries) != 4 {
		t.Fatalf("reconciled siblings: %v, %v", entries, err)
	}
	for _, entry := range entries {
		if entry.Directory && entry.Folder.State != FolderReady {
			t.Fatalf("folder stayed stale: %+v", entry)
		}
	}
}

func TestCatalogMovePublishesChangedEntriesAndFolderSizes(t *testing.T) {
	catalog, root := catalogFixture(t)
	stamp := time.Unix(1_700_000_000, 0)
	for _, name := range []string{"small", "empty", "large", "large/deep"} {
		if err := os.Chtimes(filepath.Join(root.Path, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root.Path, "small", "asset.bin"), filepath.Join(root.Path, "empty", "moved.bin")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"small", "empty"} {
		if err := os.Chtimes(filepath.Join(root.Path, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.Invalidate(t.Context(), root.ID, "."); err != nil {
		t.Fatal(err)
	}
	scan := func() CatalogChangeBatch {
		t.Helper()
		var batch CatalogChangeBatch
		if err := catalog.scan(t.Context(), root, ".", nil, DefaultGlobalIgnores(), WorkspaceIgnores{}, nil, &batch); err != nil {
			t.Fatal(err)
		}
		return batch
	}
	batch := scan()
	got := make(map[string]CatalogFields)
	for _, change := range batch.Paths {
		if change.Path.RootID != root.ID {
			t.Fatalf("unexpected change scope: %+v", change)
		}
		got[change.Path.Relative] = change.Fields
	}
	if got["small/asset.bin"]&CatalogMembership == 0 || got["empty/moved.bin"]&CatalogMembership == 0 ||
		got["small"]&CatalogSize == 0 || got["empty"]&CatalogSize == 0 || len(got) != 4 || batch.Revision == 0 {
		t.Fatalf("move did not publish both parents and exact changed paths: %+v", batch)
	}
	if err := catalog.Invalidate(t.Context(), root.ID, "."); err != nil {
		t.Fatal(err)
	}
	if batch := scan(); !batch.Empty() {
		t.Fatalf("transient summary invalidation looked like a disk change: %+v", batch)
	}
}

func TestSessionWatchPublishesExternalMove(t *testing.T) {
	root := Root{ID: "root", Path: t.TempDir()}
	for _, directory := range []string{"source", "target"} {
		if err := os.Mkdir(filepath.Join(root.Path, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	from, to := filepath.Join(root.Path, "source", "asset.bin"), filepath.Join(root.Path, "target", "asset.bin")
	if err := os.WriteFile(from, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, t.TempDir(), Workspace{ID: "watch", Roots: []Root{root}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	batches := make(chan CatalogChangeBatch, 32)
	stop, err := session.SubscribeCatalogChanges(func(batch CatalogChangeBatch) {
		select {
		case batches <- batch:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		rows, err := session.Catalog.Ordered(ctx, Query{RootID: root.ID, Directory: "source"})
		if err == nil && len(rows) == 1 && !session.Status().Running {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("initial source directory did not reconcile")
		}
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	var source, target bool
	for !source || !target {
		select {
		case batch := <-batches:
			if batch.Generation != session.Generation || batch.Revision == 0 {
				t.Fatalf("change batch did not identify its committed session: %+v", batch)
			}
			for _, change := range batch.Paths {
				if change.Fields&CatalogMembership != 0 {
					source = source || change.Path.Relative == "source/asset.bin"
					target = target || change.Path.Relative == "target/asset.bin"
				}
			}
		case <-ctx.Done():
			t.Fatalf("external move was not reconciled in both parents: source=%t target=%t", source, target)
		}
	}
	entries, err := session.Browse(ctx, Query{RootID: root.ID, Directory: "target"})
	if err != nil || len(entries) != 1 || entries[0].Relative != "target/asset.bin" {
		t.Fatalf("mounted browse did not expose the move: %v, %v", entries, err)
	}
}

func TestQueuedSortCannotOverwriteLaterMCPPreference(t *testing.T) {
	store, err := OpenWorkspaces(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	older := SortSpec{Field: SortSize, FoldersFirst: true}
	version, err := store.ReserveSort(older)
	if err != nil {
		t.Fatal(err)
	}
	latest := SortSpec{Field: SortModified, Descending: true}
	if err := store.SaveSort(latest); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitSort(version, older); err != nil {
		t.Fatal(err)
	}
	if got := store.Snapshot().Sort; got != latest {
		t.Fatalf("stale GUI write won: %+v", got)
	}
}

func TestPageCompletenessRetainsFailuresInOtherMounts(t *testing.T) {
	catalog, root := catalogFixture(t)
	other := Root{ID: "offline", Path: filepath.Join(t.TempDir(), "missing")}
	if err := catalog.Scan(t.Context(), other, ".", nil); err == nil {
		t.Fatal("missing root unexpectedly scanned")
	}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	query := Query{Scope: "workspace:one", Roots: []string{root.ID, other.ID}, RootID: other.ID}
	page, err := catalog.ListPage(t.Context(), query, "")
	if err != nil || page.Complete || page.Diagnostic == "" {
		t.Fatalf("offline mount reported complete: %+v, %v", page, err)
	}
	query.RootID = ""
	page, err = catalog.ListPage(t.Context(), query, "")
	if err != nil || page.Complete {
		t.Fatalf("partial workspace reported complete: %+v, %v", page, err)
	}
	if err := os.MkdirAll(filepath.Join(other.Path, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Scan(t.Context(), other, "child", nil); err != nil {
		t.Fatal(err)
	}
	page, err = catalog.ListPage(t.Context(), query, "")
	if err != nil || page.Complete {
		t.Fatalf("child scan cleared ancestor coverage failure: %+v, %v", page, err)
	}
	if err := catalog.Scan(t.Context(), other, ".", nil); err != nil {
		t.Fatal(err)
	}
	page, err = catalog.ListPage(t.Context(), query, "")
	if err != nil || !page.Complete {
		t.Fatalf("covering scan did not restore completeness: %+v, %v", page, err)
	}
}

func catalogFixture(t *testing.T) (*Catalog, Root) {
	t.Helper()
	root := Root{ID: "root", Path: t.TempDir()}
	for relative, size := range map[string]int{"large/deep/asset.bin": 30, "small/asset.bin": 3, "afile.bin": 1} {
		path := filepath.Join(root.Path, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root.Path, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	catalog, err := OpenCatalog(t.Context(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = catalog.Close() })
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	return catalog, root
}

func TestFolderTotalsAndNumericOrdering(t *testing.T) {
	catalog, root := catalogFixture(t)
	query := Query{RootID: root.ID, Directory: ".", Sort: SortSpec{Field: SortSize, FoldersFirst: true}}
	check := func(want []string) {
		t.Helper()
		entries, err := catalog.List(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("order %v, want %v", names, want)
		}
		for _, entry := range entries {
			if entry.Name == "large" && (entry.Folder == nil || entry.Folder.Bytes != 30 || entry.Folder.Files != 1 || entry.Folder.Folders != 1) {
				t.Fatalf("large summary %+v", entry.Folder)
			}
			if entry.Name == "empty" && (entry.Folder == nil || entry.Folder.State != FolderReady || entry.Folder.Bytes != 0) {
				t.Fatalf("empty summary %+v", entry.Folder)
			}
		}
	}
	check([]string{"empty", "small", "large", "afile.bin"})
	query.Sort.Descending = true
	check([]string{"large", "small", "empty", "afile.bin"})
	if err := catalog.Invalidate(t.Context(), root.ID, "small"); err != nil {
		t.Fatal(err)
	}
	check([]string{"large", "empty", "small", "afile.bin"})
	query.Sort = SortSpec{Field: SortName}
	check([]string{"afile.bin", "empty", "large", "small"})
}

func TestSubtreeScanUpdatesAncestorTotalsAndCancellation(t *testing.T) {
	catalog, root := catalogFixture(t)
	if err := os.WriteFile(filepath.Join(root.Path, "large", "deep", "asset.bin"), make([]byte, 51), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Scan(t.Context(), root, "large/deep", nil); err != nil {
		t.Fatal(err)
	}
	entries, err := catalog.List(t.Context(), Query{RootID: root.ID, Directory: "."})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name == "large" && entry.Folder.Bytes != 51 {
			t.Fatalf("ancestor retained %d bytes", entry.Folder.Bytes)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := catalog.Scan(ctx, root, ".", nil); err == nil {
		t.Fatal("cancelled scan succeeded")
	}
	entries, err = catalog.List(t.Context(), Query{RootID: root.ID, Directory: "."})
	if err != nil || len(entries) != 4 {
		t.Fatalf("cancel discarded snapshot %v, %v", entries, err)
	}
}

func TestCursorBindsSortRevisionAndSession(t *testing.T) {
	catalog, root := catalogFixture(t)
	query := Query{Scope: "workspace:session-one", RootID: root.ID, Directory: ".", Limit: 1}
	first, err := catalog.ListPage(t.Context(), query, "")
	if err != nil || first.Cursor == "" {
		t.Fatalf("first page %+v, %v", first, err)
	}
	second, err := catalog.ListPage(t.Context(), query, first.Cursor)
	if err != nil || first.Entries[0].ID == second.Entries[0].ID {
		t.Fatalf("second page %+v, %v", second, err)
	}
	different := query
	different.Scope = "other:session"
	if _, err := catalog.ListPage(t.Context(), different, first.Cursor); err == nil {
		t.Fatal("accepted a foreign session cursor")
	}
	different = query
	different.Sort = SortSpec{Field: SortSize, FoldersFirst: true}
	if _, err := catalog.ListPage(t.Context(), different, first.Cursor); err == nil {
		t.Fatal("accepted a different sort")
	}
	if err := catalog.Scan(t.Context(), root, ".", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ListPage(t.Context(), query, first.Cursor); err == nil {
		t.Fatal("accepted an obsolete revision")
	}
}

func TestGlobalSortSurvivesWorkspaceSwitchAndRestart(t *testing.T) {
	state := t.TempDir()
	store, err := OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	one, err := store.Add("One", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Add("Two", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sort := SortSpec{Field: SortSize, Descending: true, FoldersFirst: false}
	if err := store.SaveSort(sort); err != nil {
		t.Fatal(err)
	}
	if err := store.Select(one.ID); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspaces(state)
	if err != nil || reopened.Snapshot().Sort != sort {
		t.Fatalf("saved sort missing %v", err)
	}
}
