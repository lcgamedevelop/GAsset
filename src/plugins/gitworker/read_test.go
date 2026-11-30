package gitworker

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitStatusAndDiffUseSeparateIndexAndWorktree(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, empty, err := gitHistory(ctx, nil, sdk.RepositoryRequest{Root: root}); err != nil || len(empty.Commits) != 0 {
		t.Fatalf("unborn history = %+v, %v", empty, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	const name = "tracked.txt"
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stage := func() {
		t.Helper()
		if _, err := worktree.Add(name); err != nil {
			t.Fatal(err)
		}
	}
	write("base\n")
	stage()
	commit, err := worktree.Commit("Fixture", &git.CommitOptions{
		Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	write("staged edit\n")
	stage()
	write("unstaged edit\n")
	_, status, err := gitStatus(ctx, nil, sdk.RepositoryRequest{Root: root})
	if err != nil || status.Head != commit.String() || len(status.Changes) != 2 ||
		status.Changes[0].Staged || !status.Changes[1].Staged || status.Changes[0].Path != name || status.Changes[1].Path != name {
		t.Fatalf("both changes = %+v, %v", status, err)
	}
	_, staged, err := gitDiff(ctx, nil, sdk.RepositoryRequest{Root: root, File: name, Staged: true})
	if err != nil || staged.Before != "base\n" || staged.After != "staged edit\n" {
		t.Fatalf("staged diff = %+v, %v", staged, err)
	}
	_, unstaged, err := gitDiff(ctx, nil, sdk.RepositoryRequest{Root: root, File: name})
	if err != nil || unstaged.Before != "staged edit\n" || unstaged.After != "unstaged edit\n" {
		t.Fatalf("unstaged diff = %+v, %v", unstaged, err)
	}
}
