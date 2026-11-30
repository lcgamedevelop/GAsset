package gitworker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitCommitRejectsRestagingAndPreservesWorktree(t *testing.T) {
	req := gitWriteFixture(t)
	const file = "file [literal].txt"
	req.File = file
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(req.Root, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stage := func() {
		t.Helper()
		if _, _, err := gitStage(t.Context(), nil, req); err != nil {
			t.Fatal(err)
		}
	}
	review := func() sdk.CommitReview {
		t.Helper()
		_, value, err := gitPrepareCommit(t.Context(), nil, req)
		if err != nil || !value.CanCommit || len(value.Files) != 1 || value.Files[0].Path != req.File {
			t.Fatalf("commit review = %+v, %v", value, err)
		}
		return value
	}
	write("initial\n")
	stage()
	_, _, err := gitUnstage(t.Context(), nil, req)
	if err != nil {
		t.Fatalf("unstage before the first commit: %v", err)
	}
	if actual, err := os.ReadFile(filepath.Join(req.Root, file)); err != nil || string(actual) != "initial\n" {
		t.Fatalf("unstaging changed the worktree: %q, %v", actual, err)
	}
	stage()
	old := review()
	write("restaged\n")
	stage()
	req.Revision, req.Message = old.Revision, "Reviewed index"
	if _, _, err := gitCommit(t.Context(), nil, req); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("restaged index accepted without review: %v", err)
	}
	fresh := review()
	write("still unstaged\n")
	if current := review(); current.Revision != fresh.Revision {
		t.Fatal("an unrelated working copy edit changed the staged revision")
	}
	req.Revision = fresh.Revision
	_, receipt, err := gitCommit(t.Context(), nil, req)
	if err != nil || receipt.Effects != "committed" || receipt.CommitOID == "" || receipt.PreviousHead != "" {
		t.Fatalf("commit receipt = %+v, %v", receipt, err)
	}
	_, diff, err := gitDiff(t.Context(), nil, sdk.RepositoryRequest{Root: req.Root, File: file})
	if err != nil || diff.Before != "restaged\n" || diff.After != "still unstaged\n" {
		t.Fatalf("first commit touched the unstaged version: %+v, %v", diff, err)
	}
	req.Revision = ""
	stage()
	req.Revision = review().Revision
	_, second, err := gitCommit(t.Context(), nil, req)
	if err != nil || second.Effects != "committed" || second.PreviousHead != receipt.CommitOID {
		t.Fatalf("existing branch commit receipt = %+v, %v", second, err)
	}
}

func gitWriteFixture(t *testing.T) sdk.RepositoryRequest {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git executable is unavailable")
	}
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.test"},
		{"config", "commit.gpgsign", "false"}, {"config", "core.hooksPath", ".git/unused-hooks"},
	} {
		if _, err := localGit(t.Context(), root, args...); err != nil {
			t.Fatal(err)
		}
	}
	identify := func(path string) string {
		entry, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer entry.Close()
		identity, err := library.FileIdentity(entry)
		if err != nil {
			t.Fatal(err)
		}
		return identity
	}
	digest := sha256.Sum256([]byte(identify(root) + "\x00" + identify(filepath.Join(root, ".git"))))
	return sdk.RepositoryRequest{Root: root, Identity: hex.EncodeToString(digest[:])}
}
