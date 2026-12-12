package gitworker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestBranchHistoryPinsBranchAndShallowSnapshots(t *testing.T) {
	request := gitWriteFixture(t)
	run := func(args ...string) string {
		t.Helper()
		output, err := localGit(t.Context(), request.Root, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(output))
	}
	run("symbolic-ref", "HEAD", "refs/heads/dev")
	run("commit", "--allow-empty", "-m", "Root")
	root := run("rev-parse", "HEAD")
	run("checkout", "-b", "topic")
	run("commit", "--allow-empty", "-m", "Topic")
	topic := run("rev-parse", "HEAD")
	run("checkout", "dev")
	run("commit", "--allow-empty", "-m", "Dev")
	dev := run("rev-parse", "HEAD")
	run("merge", "--no-ff", "-m", "Merge topic", "topic")
	merge := run("rev-parse", "HEAD")
	run("update-ref", "refs/remotes/origin/topic", topic)
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/topic")
	run("tag", "exclude-tag", root)

	one := 1
	branchReq := request
	branchReq.Limit = &one
	branches, err := readBranches(t.Context(), branchReq)
	if err != nil || branches.HeadState != "attached" || branches.HeadOID != merge ||
		branches.CheckedOutRef != "refs/heads/dev" || len(branches.Branches) != 1 {
		t.Fatalf("first branch page: %+v, %v", branches, err)
	}
	names := []string{branches.Branches[0].Ref}
	for cursor := branches.Cursor; cursor != ""; {
		branchReq.Cursor = cursor
		page, err := readBranches(t.Context(), branchReq)
		if err != nil || page.Revision != branches.Revision || len(page.Branches) != 1 {
			t.Fatalf("branch continuation: %+v, %v", page, err)
		}
		names = append(names, page.Branches[0].Ref)
		cursor = page.Cursor
	}
	if !slices.Equal(names, []string{"refs/heads/dev", "refs/heads/topic", "refs/remotes/origin/topic"}) {
		t.Fatalf("concrete references: %v", names)
	}

	request.Ref, request.Limit = "all", &one
	page, err := ReadHistory(t.Context(), request)
	if err != nil || page.BranchRevision != branches.Revision || len(page.Commits) != 1 ||
		page.Commits[0].OID != merge || !slices.Equal(page.Commits[0].ParentOIDs, []string{dev, topic}) {
		t.Fatalf("first graph page: %+v, %v", page, err)
	}
	firstCursor := page.Cursor
	seen := map[string]int{merge: 0}
	for cursor := page.Cursor; cursor != ""; {
		request.Cursor = cursor
		older, err := ReadHistory(t.Context(), request)
		if err != nil || older.Revision != page.Revision || len(older.Commits) != 1 {
			t.Fatalf("history continuation: %+v, %v", older, err)
		}
		oid := older.Commits[0].OID
		if _, duplicate := seen[oid]; duplicate {
			t.Fatalf("duplicate graph node %s", oid)
		}
		seen[oid] = len(seen)
		cursor = older.Cursor
	}
	if len(seen) != 4 || seen[root] != 3 || seen[dev] == 0 || seen[topic] == 0 {
		t.Fatalf("graph did not place children before the root: %v", seen)
	}
	request.Ref, request.Cursor = "refs/remotes/origin/topic", firstCursor
	if _, err := ReadHistory(t.Context(), request); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("cursor crossed a branch filter: %v", err)
	}
	request.Cursor = ""
	remotePage, err := ReadHistory(t.Context(), request)
	if err != nil || len(remotePage.Commits) != 1 || remotePage.Commits[0].OID != topic ||
		run("symbolic-ref", "HEAD") != "refs/heads/dev" {
		t.Fatalf("remote branch read changed the checkout or selected the wrong commit: %+v, %v", remotePage, err)
	}

	run("update-ref", "refs/remotes/origin/topic", root)
	request.Ref, request.Cursor = "all", firstCursor
	if _, err := ReadHistory(t.Context(), request); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("moved remote tip preserved the old history cursor: %v", err)
	}
	branchReq.Cursor = branches.Cursor
	if _, err := readBranches(t.Context(), branchReq); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("moved remote tip preserved the old branch cursor: %v", err)
	}

	request.Ref, request.Cursor = "refs/heads/topic", ""
	full, err := ReadHistory(t.Context(), request)
	if err != nil || full.Cursor == "" {
		t.Fatalf("unshallowed history: %+v, %v", full, err)
	}
	if err := os.WriteFile(filepath.Join(request.Root, ".git", "shallow"), []byte(topic+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	request.Cursor = full.Cursor
	if _, err := ReadHistory(t.Context(), request); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("shallow boundary change preserved the cursor: %v", err)
	}
	request.Cursor = ""
	shallow, err := ReadHistory(t.Context(), request)
	if err != nil || shallow.Cursor != "" || len(shallow.Commits) != 1 ||
		!shallow.Commits[0].Shallow || len(shallow.Commits[0].ParentOIDs) != 0 {
		t.Fatalf("shallow graph: %+v, %v", shallow, err)
	}
}
