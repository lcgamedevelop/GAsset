package headless

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestHostWorkspaceScopesAndIndependentGitLifecycle(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the Git executable is unavailable")
	}
	state := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	client, stop := startTestMCP(t, ctx, state)
	if workspaces, err := client.Workspaces(ctx); err != nil || len(workspaces) != 0 {
		t.Fatalf("empty host listed workspaces: %+v, %v", workspaces, err)
	}
	if toolAvailable(t, ctx, client, remote.Workspace{}, "gasset.git.status") {
		t.Fatal("the application scope exposed a workspace command")
	}
	mount := t.TempDir()
	repository, err := git.PlainInit(mount, false)
	if err != nil {
		t.Fatal(err)
	}
	config, err := repository.Config()
	if err != nil {
		t.Fatal(err)
	}
	config.User.Name, config.User.Email = "Git Fixture", "fixture@example.test"
	config.Raw.Section("commit").SetOption("gpgsign", "false")
	config.Raw.Section("core").SetOption("hooksPath", ".git/no-hooks")
	if err := repository.SetConfig(config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mount, "fixture.txt"), []byte("fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := addTestWorkspace(t, ctx, client, "First", mount)
	b := addTestWorkspace(t, ctx, client, "Second", t.TempDir())
	roots, err := client.Roots(ctx, a)
	if err != nil || len(roots) != 1 {
		t.Fatalf("workspace mounts: %+v, %v", roots, err)
	}
	gitClient := gitproject.Client{Connection: client, Workspace: a}
	candidate, err := gitClient.Inspect(ctx, roots[0].ID, ".")
	if err != nil {
		t.Fatal(err)
	}
	project, err := gitClient.Register(ctx, roots[0].ID, ".", candidate)
	if err != nil {
		t.Fatal(err)
	}
	var first, second library.LogicalView
	callTestTool(t, ctx, client, a, "gasset.framework.view.open", struct{}{}, &first)
	callTestTool(t, ctx, client, a, "gasset.framework.view.open", struct{}{}, &second)
	gitClient.ViewID = first.ID
	if err := gitClient.Select(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	gitClient.ViewID = second.ID
	if result, err := gitClient.List(ctx); err != nil || result.Selected != "" {
		t.Fatalf("selection crossed view sessions: %+v, %v", result, err)
	}
	if err := client.CallTool(ctx, "gasset.framework.view.state", b, map[string]string{"view_session_id": first.ID}, &second); !errors.Is(err, remote.ErrStale) {
		t.Fatalf("selection crossed workspaces: %v", err)
	}
	callTestTool(t, ctx, client, a, "gasset.framework.view.close", map[string]string{"view_session_id": first.ID}, &map[string]bool{})
	if status, err := gitClient.SetStaged(ctx, project.ID, "fixture.txt", true); err != nil || len(status.Changes) == 0 {
		t.Fatalf("stage result: %+v, %v", status, err)
	}
	review, err := gitClient.PrepareCommit(ctx, project.ID)
	if err != nil || !review.CanCommit {
		t.Fatalf("commit review: %+v, %v", review, err)
	}
	const requestID = "recorded-commit"
	receipt, err := gitClient.Commit(ctx, requestID, project.ID, review.Revision, "Review fixture")
	if err != nil || receipt.RequestID != requestID || receipt.Effects != "committed" {
		t.Fatalf("commit receipt: %+v, %v", receipt, err)
	}
	remoteRef := "refs/remotes/origin/fixture"
	if err := repository.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(remoteRef), plumbing.NewHash(receipt.CommitOID))); err != nil {
		t.Fatal(err)
	}
	branches, err := gitClient.Branches(ctx, project.ID, "", nil)
	if err != nil || branches.HeadOID != receipt.CommitOID || !slices.ContainsFunc(branches.Branches, func(ref sdk.GitBranch) bool {
		return ref.Ref == remoteRef && ref.TipOID == receipt.CommitOID
	}) {
		t.Fatalf("branch discovery through the Git worker: %+v, %v", branches, err)
	}
	history, err := gitClient.History(ctx, project.ID, "", nil, remoteRef)
	if err != nil || history.BranchRevision != branches.Revision || history.Revision == "" ||
		len(history.Commits) != 1 || history.Commits[0].OID != receipt.CommitOID {
		t.Fatalf("reference history through workspace MCP: %+v, %v", history, err)
	}
	repeated, err := gitClient.Commit(ctx, requestID, project.ID, review.Revision, "Review fixture")
	if err != nil || repeated.CommitOID != receipt.CommitOID {
		t.Fatalf("commit was not deduplicated: %+v, %v", repeated, err)
	}
	if _, err := gitClient.Commit(ctx, requestID, project.ID, review.Revision, "Different message"); err == nil || err.Error() != "request_conflict" {
		t.Fatalf("a request ID was reused for different input: %v", err)
	}
	callTestTool(t, ctx, client, remote.Workspace{}, "gasset.framework.workspace.close",
		map[string]string{"workspace_id": a.ID}, &map[string]bool{})
	if _, err := client.Roots(ctx, a); !errors.Is(err, remote.ErrStale) {
		t.Fatalf("retired workspace remained usable: %v", err)
	}
	reopened, err := client.OpenWorkspace(ctx, a.ID)
	if err != nil || reopened.Generation == a.Generation {
		t.Fatalf("workspace did not advance generation: %+v, %v", reopened, err)
	}
	a, gitClient.Workspace = reopened, reopened
	if _, err := gitClient.Commit(ctx, "stale-workspace-review", project.ID, review.Revision, "Stale review"); !errors.Is(err, sdk.GitStaleOwner) {
		t.Fatalf("a closed workspace's confirmation remained usable: %v", err)
	}
	var outcome library.CommandReceipt
	if err := client.CallTool(ctx, "gasset.framework.operation.get", a,
		map[string]string{"request_id": "stale-workspace-review"}, &outcome); err == nil || err.Error() != "receipt_missing" {
		t.Fatalf("a stale confirmation was admitted: %+v, %v", outcome, err)
	}
	before := gitProvider(t, ctx, client)
	dir := filepath.Join(state, "providers", "git", before.InstallationID)
	if !before.Bundled || before.InstallationID == "" {
		t.Fatalf("Git did not use the bundled installation contract: %+v", before)
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	callTestTool(t, ctx, client, remote.Workspace{}, "set_provider_enabled",
		automation.ProviderToggle{ID: "git", Generation: before.Generation, Enabled: false}, &map[string]bool{})
	if toolAvailable(t, ctx, client, a, "gasset.git.status") || toolAvailable(t, ctx, client, b, "gasset.git.status") ||
		toolAvailable(t, ctx, client, a, gitproject.BranchesTool) {
		t.Fatal("disabled Git command remained listed")
	}
	disabled := gitProvider(t, ctx, client)
	if disabled.Generation == before.Generation || disabled.InstallationID != before.InstallationID {
		t.Fatal("activation and installation identities did not change independently")
	}
	callTestTool(t, ctx, client, a, "gasset.framework.operation.get", map[string]string{"request_id": requestID}, &outcome)
	if outcome.State != "completed" || outcome.Result["commit_oid"] != receipt.CommitOID {
		t.Fatalf("receipt was unavailable after disabling Git: %+v", outcome)
	}
	if err := client.CallTool(ctx, "remove_provider", remote.Workspace{},
		automation.ProviderRequest{ID: "git", Generation: disabled.Generation}, &map[string]any{}); err == nil {
		t.Fatal("built-in Git could be uninstalled")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("built-in installation was lost: %v", err)
	}
	if _, err := client.Roots(ctx, b); err != nil {
		t.Fatalf("closing the first workspace affected the second: %v", err)
	}
	stop()
	client, _ = startTestMCP(t, ctx, state)
	a, err = client.OpenWorkspace(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if toolAvailable(t, ctx, client, a, "gasset.git.status") {
		t.Fatal("disabled Git package activated after restart")
	}
	callTestTool(t, ctx, client, a, "gasset.framework.operation.get", map[string]string{"request_id": requestID}, &outcome)
	if outcome.State != "completed" || outcome.Result["commit_oid"] != receipt.CommitOID {
		t.Fatalf("receipt did not survive restart: %+v", outcome)
	}
	disabled = gitProvider(t, ctx, client)
	callTestTool(t, ctx, client, remote.Workspace{}, "set_provider_enabled",
		automation.ProviderToggle{ID: "git", Generation: disabled.Generation, Enabled: true}, &map[string]bool{})
	if !toolAvailable(t, ctx, client, a, "gasset.git.status") {
		t.Fatal("re-enabled Git commands were not published")
	}
	gitClient.Connection, gitClient.Workspace, gitClient.ViewID = client, a, ""
	gitClient.Generation = before.Generation
	if _, err := gitClient.Status(ctx, project.ID, ""); !errors.Is(err, sdk.GitStaleOwner) {
		t.Fatalf("a retired Git binding executed against the re-enabled package: %v", err)
	}
	gitClient.Generation = ""
	status, err := gitClient.Status(ctx, project.ID, "")
	if err != nil || status.Head != receipt.CommitOID {
		t.Fatalf("the Git source or saved registration changed: %+v, %v", status, err)
	}
}

func startTestMCP(t *testing.T, ctx context.Context, state string) (*remote.Client, func()) {
	t.Helper()
	return startTestMCPWithOptions(t, ctx, Options{StateDir: state, Writes: true, Administration: true}, remote.ConnectLocal)
}

func startTestMCPWithOptions(t *testing.T, ctx context.Context, options Options,
	connect func(context.Context, string, string, remote.Identity) (*remote.Client, []remote.Workspace, error)) (*remote.Client, func()) {
	t.Helper()
	readyCtx, readyCancel := context.WithTimeout(ctx, 45*time.Second)
	defer readyCancel()
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	options.ReadyFile = filepath.Join(t.TempDir(), "ready.json")
	go func() {
		done <- Run(run, options, nil)
	}()
	var closeOnce sync.Once
	stop := func() {
		closeOnce.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(6 * time.Second):
				t.Error("headless fixture did not close")
			}
		})
	}
	t.Cleanup(stop)
	for {
		if data, err := os.ReadFile(options.ReadyFile); err == nil {
			var ready Readiness
			if err := json.Unmarshal(data, &ready); err != nil {
				t.Fatal(err)
			}
			token, err := os.ReadFile(filepath.Join(options.StateDir, "headless-token"))
			if err != nil {
				t.Fatal(err)
			}
			if ready.StartupID == "" || strings.Contains(string(data), string(token)) {
				t.Fatal("incorrect readiness credentials boundary")
			}
			client, _, err := connect(readyCtx, ready.Endpoint, string(token),
				remote.Identity{ServerID: ready.ServerID, StartupID: ready.StartupID})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			return client, stop
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("headless startup failed: %v", err)
		case <-readyCtx.Done():
			t.Fatal(readyCtx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func addTestWorkspace(t *testing.T, ctx context.Context, client *remote.Client, name, mount string) remote.Workspace {
	t.Helper()
	var workspace remote.Workspace
	callTestTool(t, ctx, client, remote.Workspace{}, "gasset.framework.workspace.add",
		map[string]any{"name": name, "mounts": []string{mount}}, &workspace)
	result, err := client.OpenWorkspace(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func callTestTool(t *testing.T, ctx context.Context, client *remote.Client, workspace remote.Workspace, tool string, input, output any) {
	t.Helper()
	if err := client.CallTool(ctx, tool, workspace, input, output); err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
}

func toolAvailable(t *testing.T, ctx context.Context, client *remote.Client, workspace remote.Workspace, name string) bool {
	t.Helper()
	tools, err := client.Tools(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func gitProvider(t *testing.T, ctx context.Context, client *remote.Client) automation.ProviderInfo {
	t.Helper()
	var details automation.ProviderDetails
	callTestTool(t, ctx, client, remote.Workspace{}, "provider_details", struct{}{}, &details)
	for _, provider := range details.Providers {
		if provider.Manifest.ID == "git" {
			return provider
		}
	}
	t.Fatal("Git is missing from the provider catalog")
	return automation.ProviderInfo{}
}
