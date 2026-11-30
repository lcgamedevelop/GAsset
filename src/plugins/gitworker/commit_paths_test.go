package gitworker

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitCommitPathsUseGitObjectsAndRenameSources(t *testing.T) {
	req := gitWriteFixture(t)
	git := func(args ...string) string {
		t.Helper()
		output, err := localGit(t.Context(), req.Root, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(output)
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(req.Root, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("old.txt", "unchanged contents\n")
	write("asset.bin", "\x00first")
	git("add", ".")
	git("commit", "-m", "Initial")
	initial := git("rev-parse", "HEAD")
	req.Revision = initial
	_, status, err := gitStatus(t.Context(), nil, req)
	if err != nil || len(status.Changes) != 2 {
		t.Fatalf("initial commit changes: %+v, %v", status, err)
	}
	git("mv", "old.txt", "new.txt")
	write("asset.bin", "\x00second")
	git("add", "asset.bin")
	git("update-index", "--add", "--cacheinfo", "160000,"+initial+",submodule")
	git("commit", "-m", "Change binary, gitlink, and path")
	req.Revision = git("rev-parse", "HEAD")
	_, status, err = gitStatus(t.Context(), nil, req)
	if err != nil || len(status.Changes) != 3 ||
		!slices.ContainsFunc(status.Changes, func(item sdk.Change) bool {
			return item.Path == "new.txt" && item.PreviousPath == "old.txt" && item.Status == "Renamed"
		}) {
		t.Fatalf("structured commit changes: %+v, %v", status, err)
	}
	req.File = "new.txt"
	_, diff, err := gitDiff(t.Context(), nil, req)
	if err != nil || diff.Before != "unchanged contents\n" || diff.After != diff.Before {
		t.Fatalf("rename did not read both snapshots: %+v, %v", diff, err)
	}
	_, status, err = gitStatus(t.Context(), nil, req)
	if err != nil || len(status.Changes) != 1 || status.Changes[0].PreviousPath != "old.txt" {
		t.Fatalf("exact rename lookup: %+v, %v", status, err)
	}
	_, pair, err := captureGitComparison(t.Context(), nil, sdk.GitCaptureRequest{RepositoryRequest: req, Scratch: t.TempDir()})
	if err != nil || pair.Before.Path != "old.txt" || pair.After.Path != "new.txt" ||
		pair.Before.State != "present" || pair.Before.Object != pair.After.Object {
		t.Fatalf("captured rename snapshots: %+v, %v", pair, err)
	}
	req.File = "submodule"
	_, diff, err = gitDiff(t.Context(), nil, req)
	if err != nil || !strings.Contains(diff.After, initial) {
		t.Fatalf("gitlink object was not displayed: %+v, %v", diff, err)
	}
	scratch := t.TempDir()
	_, pair, err = captureGitComparison(t.Context(), nil, sdk.GitCaptureRequest{RepositoryRequest: req, Scratch: scratch})
	if err != nil || pair.Before.State != "missing" || pair.After.State != "present" {
		t.Fatalf("captured gitlink snapshot: %+v, %v", pair, err)
	}
	if body, err := os.ReadFile(filepath.Join(scratch, "after")); err != nil || string(body) != diff.After {
		t.Fatalf("captured gitlink object: %q, %v", body, err)
	}
}

func TestGitMergeCommitReturnsSuccessfulReceipt(t *testing.T) {
	req := gitWriteFixture(t)
	git := func(args ...string) string {
		t.Helper()
		output, err := localGit(t.Context(), req.Root, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(output)
	}
	git("symbolic-ref", "HEAD", "refs/heads/main")
	git("commit", "--allow-empty", "-m", "Base")
	git("switch", "-c", "topic")
	if err := os.WriteFile(filepath.Join(req.Root, "topic.txt"), []byte("topic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "Topic")
	git("switch", "main")
	git("commit", "--allow-empty", "-m", "Main")
	git("merge", "--no-ff", "--no-commit", "topic")
	_, review, err := gitPrepareCommit(t.Context(), nil, req)
	if err != nil || !review.CanCommit {
		t.Fatalf("cannot review merge: %+v, %v", review, err)
	}
	req.Revision, req.Message = review.Revision, "Merge topic"
	_, receipt, err := gitCommit(t.Context(), nil, req)
	if err != nil || receipt.Effects != "committed" || receipt.CommitOID != git("rev-parse", "HEAD") {
		t.Fatalf("merge receipt: %+v, %v", receipt, err)
	}
}

func TestGitRejectedHookPreservesDiagnostic(t *testing.T) {
	req := gitWriteFixture(t)
	if err := os.WriteFile(filepath.Join(req.Root, "file.txt"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "file.txt"}, {"config", "core.hooksPath", ".git/hooks"}} {
		if _, err := localGit(t.Context(), req.Root, args...); err != nil {
			t.Fatal(err)
		}
	}
	hooks := filepath.Join(req.Root, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\necho 'fixture rejected this commit' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, review, err := gitPrepareCommit(t.Context(), nil, req)
	if err != nil || !review.CanCommit {
		t.Fatalf("review: %+v, %v", review, err)
	}
	req.Revision, req.Message = review.Revision, "Rejected"
	_, receipt, err := gitCommit(t.Context(), nil, req)
	if err != nil || receipt.Effects != "failed" || !strings.Contains(receipt.Diagnostic, "fixture rejected this commit") {
		t.Fatalf("failed receipt: %+v, %v", receipt, err)
	}
}
