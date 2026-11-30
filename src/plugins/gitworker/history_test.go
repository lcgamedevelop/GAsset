package gitworker

import (
	"errors"
	"fmt"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestHistoryPagePinsHEADAndPreservesOlderCommits(t *testing.T) {
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	appendCommit := func(i int) {
		t.Helper()
		stamp := time.Date(2025, 1, 1, 0, i, 0, 0, time.UTC)
		if _, err := worktree.Commit(fmt.Sprintf("Fixture %02d", i), &git.CommitOptions{
			AllowEmptyCommits: true, Author: &object.Signature{Name: "Git Fixture", Email: "fixture@example.test", When: stamp},
		}); err != nil {
			t.Fatal(err)
		}
	}
	request := sdk.RepositoryRequest{Root: root}
	empty, err := ReadHistory(t.Context(), request)
	if err != nil || empty.Head != "" || empty.Cursor != "" || len(empty.Commits) != 0 {
		t.Fatalf("unborn repository: %+v, %v", empty, err)
	}
	for i := 1; i <= 42; i++ {
		appendCommit(i)
	}
	first, err := ReadHistory(t.Context(), request)
	if err != nil || len(first.Commits) != 40 || first.Cursor != first.Head+":40" ||
		first.Commits[0].OID != first.Head || first.Commits[39].Subject != "Fixture 03" {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	request.Cursor = first.Cursor
	one := 1
	request.Limit = &one
	second, err := ReadHistory(t.Context(), request)
	if err != nil || len(second.Commits) != 1 || second.Commits[0].Subject != "Fixture 02" || second.Cursor != first.Head+":41" {
		t.Fatalf("second page: %+v, %v", second, err)
	}
	request.Cursor = second.Cursor
	last, err := ReadHistory(t.Context(), request)
	if err != nil || len(last.Commits) != 1 || last.Commits[0].Subject != "Fixture 01" || last.Cursor != "" {
		t.Fatalf("last page: %+v, %v", last, err)
	}
	appendCommit(43)
	if _, err := ReadHistory(t.Context(), request); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("stale continuation returned %v", err)
	}
	one, request.Cursor = 0, ""
	if _, err := ReadHistory(t.Context(), request); !errors.Is(err, sdk.GitInvalidPath) {
		t.Fatalf("zero limit returned %v", err)
	}
}
