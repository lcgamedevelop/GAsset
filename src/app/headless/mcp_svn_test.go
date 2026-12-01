package headless

import (
	"context"
	"encoding/xml"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestSVNWorkspaceMCPSelectedPathsAndReceipts(t *testing.T) {
	requireSVNFixture(t, "svn", "svnadmin")
	fixture := createSVNFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 95*time.Second)
	defer cancel()
	state := t.TempDir()
	host, stop := startTestMCP(t, ctx, state)
	workspace := addTestWorkspace(t, ctx, host, "Version Control", fixture.dir)
	roots, err := host.Roots(ctx, workspace)
	if err != nil || len(roots) != 1 {
		t.Fatalf("fixture roots: %+v, %v", roots, err)
	}
	svn := gitproject.Client{Connection: host, Workspace: workspace, Backend: gitproject.SVN}
	project := fixture.register(t, ctx, svn, roots[0].ID, "one")
	if err := host.CallTool(ctx, "gasset.git.locate_repository", workspace, map[string]string{"repo_id": project.ID}, &gitproject.Registered{}); err == nil {
		t.Fatal("a Git caller resolved an SVN project")
	}
	gitDir := filepath.Join(fixture.dir, "git")
	if _, err := git.PlainInit(gitDir, false); err != nil {
		t.Fatal(err)
	}
	gitClient := gitproject.Client{Connection: host, Workspace: workspace}
	gitProject := fixture.register(t, ctx, gitClient, roots[0].ID, "git")
	if result, err := gitClient.List(ctx); err != nil || len(result.Repositories) != 1 || result.Repositories[0].ID != gitProject.ID {
		t.Fatalf("Git registrations: %+v, %v", result, err)
	}
	if found, err := svn.Discover(ctx); err != nil || len(found.Repositories) != 2 ||
		!slices.ContainsFunc(found.Repositories, func(candidate gitproject.Discovered) bool {
			return candidate.RelativePath == "one" && candidate.Registered
		}) {
		t.Fatalf("SVN discovery: %+v, %v", found, err)
	}
	second := fixture.register(t, ctx, svn, roots[0].ID, "two")

	fixture.write(t, "one/trees/oak.txt", "oak modified\n")
	fixture.write(t, "one/trees/pine.txt", "pine left unselected\n")
	fixture.write(t, "one/--雪@.txt", "new Unicode path\n")
	fixture.svn(t, fixture.one, "propset", "fixture:kind", "wood", "trees@")
	status := fixture.status(t, ctx, svn, project.ID)
	added, err := svn.AddSVN(ctx, project.ID, "svn-add", status.SVN.StatusRevision, "--雪@.txt")
	if err != nil || added.Effects != "completed" {
		t.Fatalf("Add: %+v, %v", added, err)
	}
	status = fixture.status(t, ctx, svn, project.ID)
	for _, name := range []string{"trees/oak.txt", "trees/pine.txt", "trees", "--雪@.txt"} {
		if !slices.ContainsFunc(status.Changes, func(change sdk.Change) bool {
			return change.Path == name && change.SVN != nil && change.SVN.Selectable
		}) {
			t.Fatalf("eligible path %q missing from %+v", name, status.Changes)
		}
	}
	if diff, err := svn.Diff(ctx, project.ID, "", "trees/oak.txt", false); err != nil ||
		diff.Before != "oak\n" || diff.After != "oak modified\n" {
		t.Fatalf("working-copy diff: %+v, %v", diff, err)
	}
	if diff, err := svn.Diff(ctx, project.ID, "", "trees", false); err != nil || !strings.Contains(diff.Properties, "wood") {
		t.Fatalf("property diff: %+v, %v", diff, err)
	}
	targets := []sdk.SvnTarget{{Path: "trees/oak.txt"}, {Path: "trees"}, {Path: "--雪@.txt"}}
	review, err := svn.PrepareSVNCommit(ctx, project.ID, targets)
	if err != nil || !review.CanCommit || len(review.Files) != 3 || review.Destination != fixture.url+"/trunk" {
		t.Fatalf("SVN review: %+v, %v", review, err)
	}
	fixture.write(t, "one/trees/oak.txt", "oak changed after review\n")
	if _, err := svn.CommitSVN(ctx, "svn-stale", project.ID, review.Revision, "Stale", targets); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("changed content kept an old review valid: %v", err)
	}
	review, err = svn.PrepareSVNCommit(ctx, project.ID, targets)
	if err != nil {
		t.Fatal(err)
	}
	const request = "svn-selected"
	receipt, err := svn.CommitSVN(ctx, request, project.ID, review.Revision, "trees/oak.txt", targets)
	if err != nil || receipt.Effects != "committed" || receipt.Revision == "" || receipt.RequestID != request {
		t.Fatalf("SVN commit: %+v, %v", receipt, err)
	}
	changes := fixture.svn(t, fixture.dir, "log", "--xml", "--verbose", "-r", receipt.Revision, fixture.url)
	var published struct {
		Paths []string `xml:"logentry>paths>path"`
	}
	if err := xml.Unmarshal([]byte(changes), &published); err != nil {
		t.Fatalf("decode repository paths: %v", err)
	}
	slices.Sort(published.Paths)
	want := []string{"/trunk/--雪@.txt", "/trunk/trees", "/trunk/trees/oak.txt"}
	if !slices.Equal(published.Paths, want) {
		t.Fatalf("selected targets produced repository paths %q, want %q", published.Paths, want)
	}
	slices.Reverse(targets)
	if replay, err := svn.CommitSVN(ctx, request, project.ID, review.Revision, "trees/oak.txt", targets); err != nil || replay.Revision != receipt.Revision {
		t.Fatalf("SVN commit was not deduplicated: %+v, %v", replay, err)
	}
	status = fixture.status(t, ctx, svn, project.ID)
	if status.SVN.RevisionState != "mixed" || len(status.Changes) != 1 || status.Changes[0].Path != "trees/pine.txt" {
		t.Fatalf("post-commit status and mixed revisions: %+v", status)
	}

	scopes, err := svn.SVNScopes(ctx, project.ID)
	branch := ""
	for _, scope := range scopes.Scopes {
		if scope.Location == "branches/summer" {
			branch = scope.ID
		}
	}
	if err != nil || branch == "" {
		t.Fatalf("SVN location catalog: %+v, %v", scopes, err)
	}
	svn.Scope = branch
	history, err := svn.History(ctx, project.ID, "", nil)
	if err != nil || len(history.Commits) != 1 || history.Commits[0].Subject != "Summer branch" {
		t.Fatalf("branch history crossed the copy boundary: %+v, %v", history, err)
	}
	svn.Scope = "current"
	limit := 1
	page, err := svn.History(ctx, project.ID, "", &limit)
	if err != nil || len(page.Commits) != 1 || page.Cursor == "" || page.Commits[0].Hash != receipt.Revision {
		t.Fatalf("first SVN history page: %+v, %v", page, err)
	}
	next, err := svn.History(ctx, project.ID, page.Cursor, &limit)
	if err != nil || len(next.Commits) != 1 || next.Commits[0].Hash == page.Commits[0].Hash || next.Revision != page.Revision {
		t.Fatalf("next SVN history page: %+v, %v", next, err)
	}
	files, err := svn.Status(ctx, project.ID, receipt.Revision)
	if err != nil || len(files.Changes) != 3 {
		t.Fatalf("changed files for revision: %+v, %v", files, err)
	}
	historical, err := svn.Diff(ctx, project.ID, receipt.Revision, "trees/oak.txt", false)
	if err != nil || historical.Before != "oak\n" || historical.After != "oak changed after review\n" {
		t.Fatalf("historical SVN diff: %+v, %v", historical, err)
	}
	if _, err := svn.SwitchSVN(ctx, project.ID, "svn-dirty-switch", status.SVN.StatusRevision, branch); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("dirty working copy switched: %v", err)
	}
	other := fixture.status(t, ctx, svn, second.ID)
	otherScopes, err := svn.SVNScopes(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherBranch := ""
	for _, scope := range otherScopes.Scopes {
		if scope.Location == "branches/summer" {
			otherBranch = scope.ID
		}
	}
	switched, err := svn.SwitchSVN(ctx, second.ID, "svn-switch", other.SVN.StatusRevision, otherBranch)
	if err != nil || switched.Effects != "completed" {
		t.Fatalf("SVN Switch: %+v, %v", switched, err)
	}
	if current := fixture.status(t, ctx, svn, second.ID); current.SVN.Location != "branches/summer" {
		t.Fatalf("switch invalidated the project identity: %+v", current)
	}
	fixture.svn(t, fixture.two, "switch", fixture.url+"/trunk", ".")
	fixture.write(t, "two/trees/pine.txt", "other author changed pine\n")
	fixture.svn(t, fixture.two, "commit", "-m", "External edit", "--", "trees/pine.txt@")
	updated, err := svn.UpdateSVN(ctx, project.ID, "svn-update", status.SVN.StatusRevision)
	if err != nil || updated.Effects != "completed" || !slices.Contains(updated.Conflicts, "trees/pine.txt") {
		t.Fatalf("update conflict receipt: %+v, %v", updated, err)
	}

	stop()
	readOnly, _ := startTestMCPWithOptions(t, ctx, Options{StateDir: state}, remote.ConnectLocal)
	reopened, err := readOnly.OpenWorkspace(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"commit", "update", "switch", "add", "register_repository", "unregister_repository"} {
		if toolAvailable(t, ctx, readOnly, reopened, "gasset.svn."+action) {
			t.Fatalf("read-only grant advertised SVN %s", action)
		}
	}
	var recovered library.CommandReceipt
	callTestTool(t, ctx, readOnly, reopened, "gasset.framework.operation.get", map[string]string{"request_id": request}, &recovered)
	if recovered.State != "completed" || recovered.Result["revision"] != receipt.Revision {
		t.Fatalf("SVN receipt after restart: %+v", recovered)
	}
}

func TestSVNRepositoryBoundariesAndDirectoryReview(t *testing.T) {
	requireSVNFixture(t, "svn", "svnadmin", "svnlook")
	f := createSVNFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	host, _ := startTestMCP(t, ctx, t.TempDir())
	workspace := addTestWorkspace(t, ctx, host, "SVN boundaries", f.dir)
	roots, err := host.Roots(ctx, workspace)
	if err != nil || len(roots) != 1 {
		t.Fatalf("fixture roots: %+v, %v", roots, err)
	}
	svn := gitproject.Client{Connection: host, Workspace: workspace, Backend: gitproject.SVN}
	project := f.register(t, ctx, svn, roots[0].ID, "one")
	f.svn(t, f.one, "update")
	copyTargets := []sdk.SvnTarget{{Path: "copied", Subtree: true}}
	f.svn(t, f.one, "copy", f.url+"/trunk/trees", "copied")
	copyReview, err := svn.PrepareSVNCommit(ctx, project.ID, copyTargets)
	if err != nil || len(copyReview.Files) != 1 || copyReview.Files[0].SVN.CopySource != f.url+"/trunk/trees" {
		t.Fatalf("copy proposal lacks repository provenance: %+v, %v", copyReview, err)
	}
	f.svn(t, f.one, "revert", "--depth", "infinity", "copied@")
	if err := os.RemoveAll(filepath.Join(f.one, "copied")); err != nil {
		t.Fatal(err)
	}
	f.svn(t, f.one, "copy", f.url+"/branches/summer/trees", "copied")
	if _, err := svn.CommitSVN(ctx, "stale-copy-source", project.ID, copyReview.Revision, "Stale copy", copyTargets); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("a different copy source could use the old review: %v", err)
	}
	f.svn(t, f.one, "switch", f.url+"/branches/summer/trees", "trees")
	f.write(t, "one/trees/oak.txt", "change in switched child")
	status := f.status(t, ctx, svn, project.ID)
	assertExcluded := func(path, reason string, status sdk.RepositoryStatus) {
		t.Helper()
		if !slices.ContainsFunc(status.Changes, func(change sdk.Change) bool {
			return change.Path == path && change.SVN.Problem == reason && !change.SVN.Selectable
		}) {
			t.Fatalf("%s is not marked ineligible: %+v", path, status)
		}
		if review, err := svn.PrepareSVNCommit(ctx, project.ID, []sdk.SvnTarget{{Path: path}}); err == nil &&
			(review.CanCommit || review.SVNProblem == nil || review.SVNProblem.Path != path) {
			t.Fatalf("review accepted ineligible path %q", path)
		}
	}
	assertExcluded("trees/oak.txt", "svn_switched", status)
	f.svn(t, f.one, "revert", "trees/oak.txt@")
	f.svn(t, f.one, "switch", f.url+"/trunk/trees", "trees")
	f.svn(t, f.one, "propset", "svn:externals", "^/branches/summer/trees/oak.txt external.txt", ".@")
	f.svn(t, f.one, "update")
	f.write(t, "one/external.txt", "unreviewed external")
	assertExcluded("external.txt", "svn_external", f.status(t, ctx, svn, project.ID))
	f.svn(t, f.one, "rm", "trees@")
	status = f.status(t, ctx, svn, project.ID)
	if !slices.ContainsFunc(status.Changes, func(change sdk.Change) bool {
		return change.Path == "trees" && change.SVN.Subtree && change.SVN.Selectable
	}) {
		t.Fatalf("directory delete did not request subtree review: %+v", status)
	}
	if review, err := svn.PrepareSVNCommit(ctx, project.ID, []sdk.SvnTarget{{Path: "trees"}}); err == nil &&
		(review.CanCommit || review.SVNProblem == nil || review.SVNProblem.Code != "svn_subtree_review_required") {
		t.Fatal("review accepted an implicit subtree effect")
	}
	targets := []sdk.SvnTarget{{Path: "trees", Subtree: true}}
	review, err := svn.PrepareSVNCommit(ctx, project.ID, targets)
	if err != nil || len(review.Files) != 1 || !review.Files[0].SVN.Subtree {
		t.Fatalf("explicit directory review: %+v, %v", review, err)
	}
	receipt, err := svn.CommitSVN(ctx, "delete-subtree", project.ID, review.Revision, "Delete reviewed subtree", targets)
	if err != nil || receipt.Effects != "committed" {
		t.Fatalf("directory commit: %+v, %v", receipt, err)
	}
	changed := strings.TrimSpace(f.command(t, f.dir, "svnlook", "changed", "-r", receipt.Revision, f.repository))
	if changed != "D   trunk/trees/" {
		t.Fatalf("unexpected server subtree effect: %s", changed)
	}
}

type svnTestFixture struct {
	dir, repository, url, one, two, config string
}

func requireSVNFixture(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("GASSET_REQUIRE_SVN") == "1" {
				t.Fatalf("the SVN fixture requires %s: %v", tool, err)
			}
			t.Skipf("the SVN fixture requires %s", tool)
		}
	}
}

func createSVNFixture(t *testing.T) svnTestFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := svnTestFixture{dir: dir, one: filepath.Join(dir, "one"), two: filepath.Join(dir, "two"),
		repository: filepath.Join(dir, "repository"), config: filepath.Join(dir, "config")}
	fileURL := filepath.ToSlash(f.repository)
	if runtime.GOOS == "windows" {
		fileURL = "/" + fileURL
	}
	f.url = (&url.URL{Scheme: "file", Path: fileURL}).String()
	f.command(t, dir, "svnadmin", "create", f.repository)
	f.svn(t, dir, "mkdir", f.url+"/trunk", f.url+"/branches", f.url+"/tags", "-m", "Repository layout")
	f.svn(t, dir, "checkout", f.url+"/trunk", f.one)
	f.write(t, "one/trees/oak.txt", "oak\n")
	f.write(t, "one/trees/pine.txt", "pine\n")
	f.svn(t, f.one, "add", "--", "trees@")
	f.svn(t, f.one, "commit", "-m", "Initial trees", "--", ".@")
	f.svn(t, dir, "copy", f.url+"/trunk", f.url+"/branches/summer", "-m", "Summer branch")
	f.svn(t, dir, "checkout", f.url+"/trunk", f.two)
	return f
}

func (f svnTestFixture) write(t *testing.T, path, contents string) {
	t.Helper()
	name := filepath.Join(f.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f svnTestFixture) command(t *testing.T, cwd, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = cwd
	if runtime.GOOS == "linux" {
		// SVN can materialize paths written through the worker's UTF-8 locale.
		cmd.Env = append(cmd.Environ(), "LC_ALL=C.UTF-8")
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, output)
	}
	return string(output)
}

func (f svnTestFixture) svn(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	return f.command(t, cwd, "svn", append([]string{"--non-interactive", "--config-dir", f.config}, args...)...)
}

func (f svnTestFixture) register(t *testing.T, ctx context.Context, client gitproject.Client, root, path string) gitproject.Registered {
	t.Helper()
	candidate, err := client.Inspect(ctx, root, path)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := client.Register(ctx, root, path, candidate)
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

func (f svnTestFixture) status(t *testing.T, ctx context.Context, client gitproject.Client, id string) sdk.RepositoryStatus {
	t.Helper()
	status, err := client.Status(ctx, id, "")
	if err != nil || status.SVN == nil || status.SVN.StatusRevision == "" {
		t.Fatalf("SVN working copy: %+v, %v", status, err)
	}
	return status
}
