package gitproject

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProjectRegistrationScopePersistenceAndConcurrentDuplicate(t *testing.T) {
	ctx := t.Context()
	mount := t.TempDir()
	repository := filepath.Join(mount, "Project with spaces")
	child := filepath.Join(repository, "Nested")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := git.PlainInit(repository, false); err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(mount, "ordinary")
	if err := os.Mkdir(ordinary, 0o700); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host, err := plugins.OpenHost(ctx, state, executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.CloseScope("") })
	provider, ok := host.Find(ProviderID)
	if !ok {
		t.Fatal("Git provider was not installed")
	}
	catalogPath := filepath.Join(state, "catalog.sqlite")
	catalog, err := library.OpenCatalog(ctx, catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = catalog.Close() }()
	workspace := library.Workspace{
		ID: "one", Roots: []library.Root{{ID: "outer", Path: mount}, {ID: "inner", Path: repository}},
	}
	session := &library.Session{Workspace: workspace, Context: ctx, Catalog: catalog}
	projects := Projects{Session: session, Providers: host, Generation: provider.Generation}
	relative := "Project with spaces/Nested"
	candidate, err := projects.Inspect(ctx, "outer", relative)
	if err != nil || candidate.RootID != "inner" || candidate.RelativePath != "." || candidate.RootPath != repository {
		t.Fatalf("inspect nested folder = %+v, %v", candidate, err)
	}
	if _, err := projects.Inspect(ctx, "", t.TempDir()); !errors.Is(err, ErrPermission) {
		t.Fatalf("inspect folder outside mounts: %v", err)
	}
	if _, err := projects.Inspect(ctx, "", ordinary); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("inspect ordinary folder: %v", err)
	}
	stale := candidate
	stale.Identity = "stale"
	if _, err := projects.Register(ctx, "outer", relative, stale); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("register stale candidate: %v", err)
	}
	var ids [2]string
	var group sync.WaitGroup
	for index := range ids {
		group.Go(func() {
			value, err := projects.Register(ctx, "outer", relative, candidate)
			if err != nil {
				t.Errorf("register repository: %v", err)
			}
			ids[index] = value.ID
		})
	}
	group.Wait()
	if ids[0] == "" || ids[0] != ids[1] {
		t.Fatalf("duplicate registration returned %v", ids)
	}

	if err := catalog.Close(); err != nil {
		t.Fatal(err)
	}
	catalog, err = library.OpenCatalog(ctx, catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	session.Catalog = catalog
	page, err := projects.List(ctx)
	if err != nil || len(page.Repositories) != 1 || !page.Repositories[0].Available || page.Selected != "" {
		t.Fatalf("reopen registry: %+v, %v", page, err)
	}
	moved := filepath.Join(mount, "Renamed")
	if err := os.Rename(repository, moved); err != nil {
		t.Fatal(err)
	}
	page, err = projects.List(ctx)
	if err != nil || len(page.Repositories) != 1 || page.Repositories[0].Available ||
		page.Repositories[0].Error != string(ErrMissing) {
		t.Fatalf("missing worktree listing: %+v, %v", page, err)
	}
	removed, err := projects.Remove(ctx, ids[0])
	if err != nil || !removed {
		t.Fatalf("remove registration = %v, %v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(moved, ".git")); err != nil {
		t.Fatalf("remove affected worktree: %v", err)
	}
}

func TestWorkspaceMCPRegistrationRoundTrip(t *testing.T) {
	ctx := t.Context()
	mount := t.TempDir()
	if _, err := git.PlainInit(mount, false); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host, err := plugins.OpenHost(ctx, state, executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.CloseScope("") })
	catalog, err := library.OpenCatalog(ctx, filepath.Join(state, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	session := &library.Session{
		Workspace: library.Workspace{ID: "probe", Roots: []library.Root{{ID: "mounted", Path: mount}}},
		Context:   ctx, Catalog: catalog,
	}
	read, refresh := connectTools(t, ctx, session, host, false)
	list, err := read.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == toolPrefix+"register_repository" || tool.Name == RegisterRepositoriesTool || tool.Name == toolPrefix+"unregister_repository" ||
			tool.Name == toolPrefix+"stage" || tool.Name == toolPrefix+"unstage" || tool.Name == toolPrefix+"commit" {
			t.Fatalf("read-only grants expose %s", tool.Name)
		}
	}
	write, _ := connectTools(t, ctx, session, host, true)
	directory := map[string]string{"root_id": "mounted", "relative_path": "."}
	var candidate Candidate
	call(t, ctx, read, "inspect_directory", directory, &candidate)
	draft := map[string]any{"root_id": "mounted", "relative_path": ".", "expected": map[string]string{
		"root_id": candidate.RootID, "relative_path": candidate.RelativePath, "identity": candidate.Identity,
		"provider_generation": candidate.Generation, "workspace_generation": candidate.WorkspaceGeneration,
	}}
	var registration Repository
	call(t, ctx, write, "register_repository", draft, &registration)
	var located Registered
	call(t, ctx, read, "locate_repository", map[string]string{"repo_id": registration.ID}, &located)
	if registration.ID == "" || located.ID != registration.ID || !located.Available || located.RootPath != mount {
		t.Fatalf("incorrect workspace result: %+v", located)
	}
	if err := host.SetEnabled(ProviderID, false); err != nil {
		t.Fatal(err)
	}
	refresh()
	list, err = read.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 0 {
		t.Fatalf("tool withdrawal: %+v, %v", list, err)
	}
}

func TestWorkspaceDiscoveryAndBatchRegistration(t *testing.T) {
	ctx := t.Context()
	outer, other := t.TempDir(), t.TempDir()
	parent := filepath.Join(outer, "Engine")
	nested := filepath.Join(parent, "a", "Nested Assets")
	unchecked := filepath.Join(parent, "a-Examples")
	tools := filepath.Join(other, "Tools")
	for _, folder := range []string{parent, nested, unchecked, tools} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := git.PlainInit(folder, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(outer, "ordinary", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	providerHost, err := plugins.OpenHost(ctx, state, executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { providerHost.CloseScope("") })
	owner, exists := providerHost.Find(ProviderID)
	if !exists {
		t.Fatal("Git provider was not installed")
	}
	catalog, err := library.OpenCatalog(ctx, filepath.Join(state, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	session := &library.Session{
		Workspace: library.Workspace{ID: "fixture", Roots: []library.Root{
			{ID: "outer", Path: outer}, {ID: "other", Path: other}, {ID: "nested", Path: nested},
		}},
		Context: ctx, Catalog: catalog, Generation: "fixture-generation",
	}
	projects := Projects{Session: session, Providers: providerHost, Generation: owner.Generation}
	candidate, err := projects.Inspect(ctx, "outer", "Engine")
	if err != nil {
		t.Fatal(err)
	}
	first, err := projects.Register(ctx, "outer", "Engine", candidate)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := connectTools(t, ctx, session, providerHost, false)
	write, _ := connectTools(t, ctx, session, providerHost, true)
	var page DiscoveryPage
	call(t, ctx, read, "discover_repositories", discoverInput{}, &page)
	found := make(map[string]Discovered)
	for _, repository := range page.Repositories {
		found[repository.RootPath] = repository
	}
	if page.Next != nil || page.Unreadable != 0 || len(page.Repositories) != 4 || len(found) != 4 ||
		!found[parent].Registered || found[nested].Registered || found[tools].Registered ||
		found[nested].RootID != "nested" || found[nested].RelativePath != "." || found[tools].RootID != "other" {
		t.Fatalf("workspace discovery: %+v", page)
	}
	var resumed DiscoveryPage
	cursor := DiscoveryCursor{RootID: "outer", Entry: "Engine/a-Examples", Generation: owner.Generation,
		WorkspaceGeneration: session.Generation}
	call(t, ctx, read, "discover_repositories", discoverInput{After: &cursor}, &resumed)
	if len(resumed.Repositories) != 3 || resumed.Repositories[0].RootPath != unchecked ||
		resumed.Repositories[1].RootPath != tools || resumed.Repositories[2].RootPath != nested {
		t.Fatalf("continuation after a directory: %+v", resumed)
	}
	if discoveryPathKey("Engine/a/b") >= discoveryPathKey("Engine/a-Examples") {
		t.Fatal("continuation order must match the directory walk")
	}

	stale := found[tools].Candidate
	stale.Identity = "changed"
	if _, err := projects.RegisterMany(ctx, []Candidate{found[nested].Candidate, stale}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("batch accepted a stale worktree: %v", err)
	}
	assertRegistered := func(count int) List {
		t.Helper()
		list, err := projects.List(ctx)
		if err != nil || len(list.Repositories) != count || list.Repositories[0].ID != first.ID {
			t.Fatalf("registry = %+v, %v", list, err)
		}
		return list
	}
	assertRegistered(1)
	batch := registerBatchInput{Expected: []registrationReview{found[nested].review(), found[tools].review()}}
	var registered RegistrationBatch
	call(t, ctx, write, "register_repositories", batch, &registered)
	if registered != (RegistrationBatch{Registered: 2, Added: 2}) {
		t.Fatalf("batch result: %+v", registered)
	}
	before := assertRegistered(3)
	call(t, ctx, write, "register_repositories", batch, &registered)
	if registered != (RegistrationBatch{Registered: 2}) {
		t.Fatalf("retried batch result: %+v", registered)
	}
	after := assertRegistered(3)
	for i, repository := range after.Repositories {
		if repository != before.Repositories[i] || repository.RootPath == unchecked {
			t.Fatalf("retried batch changed the registry: %+v", after)
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := projects.Discover(stopped, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled discovery: %v", err)
	}
}

func connectTools(t *testing.T, ctx context.Context, session *library.Session, host *plugins.Host, writes bool) (*mcp.ClientSession, func()) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	refresh := RegisterTools(server, session, nil, host, writes, comparison.Service{})
	one, two := mcp.NewInMemoryTransports()
	connection, err := server.Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture client", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession, refresh
}

func call(t *testing.T, ctx context.Context, client *mcp.ClientSession, name string, arguments any, into any) {
	t.Helper()
	reply, err := client.CallTool(ctx, &mcp.CallToolParams{Name: toolPrefix + name, Arguments: arguments})
	if err != nil || reply.IsError {
		t.Fatalf("%s: %+v, %v", name, reply, err)
	}
	body, err := json.Marshal(reply.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}
