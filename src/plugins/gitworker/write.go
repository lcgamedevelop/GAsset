package gitworker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type gitReviewState struct {
	ref, head string
	staged    string
	review    sdk.CommitReview
}

func gitPrepareCommit(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReview, error) {
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, sdk.CommitReview{}, err
	}
	state, err := readGitReview(ctx, req)
	return nil, state.review, err
}

func gitCommit(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	if req.Revision == "" || strings.TrimSpace(req.Message) == "" || len(req.Message) > 8192 ||
		strings.ContainsRune(req.Message, 0) {
		return nil, sdk.CommitReceipt{}, sdk.GitInvalidPath
	}
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, sdk.CommitReceipt{}, err
	}
	before, err := readGitReview(ctx, req)
	if err != nil {
		return nil, sdk.CommitReceipt{}, err
	}
	if req.Revision != before.review.Revision {
		return nil, sdk.CommitReceipt{}, sdk.GitVersionConflict
	}
	if !before.review.CanCommit {
		return nil, sdk.CommitReceipt{}, sdk.GitInvalidPath
	}
	_, writeErr := localGit(ctx, req.Root, "commit", "--message", req.Message)

	// A hook or an external Git process can change state during the write.
	// Verify the staged snapshot against the actual resulting commit.
	observe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	receipt := sdk.CommitReceipt{Effects: "unknown", PreviousHead: before.head}
	if writeErr != nil {
		receipt.Diagnostic = writeErr.Error()
	}
	after, err := readGitReview(observe, req)
	if err != nil || VerifyWorktreeIdentity(req.Root, req.Identity) != nil {
		return nil, receipt, nil
	}
	if after.head == before.head {
		if after.review.Revision != before.review.Revision {
			receipt.Effects = "partial"
		} else if writeErr != nil {
			receipt.Effects = "failed"
			return nil, receipt, nil
		}
		return nil, receipt, nil
	}

	receipt.CommitOID = after.head
	if after.head == "" {
		return nil, receipt, nil
	}
	diffArgs := []string{"diff-tree", "--root", "-r", "--no-commit-id", "--raw", "-z", "--no-abbrev", "--no-renames"}
	if before.head != "" {
		diffArgs = append(diffArgs, before.head)
	}
	paths, err := localGit(observe, req.Root, append(diffArgs, after.head)...)
	if err != nil {
		return nil, receipt, nil
	}
	ancestry, err := localGit(observe, req.Root, "rev-list", "--parents", "-n", "1", after.head)
	if err != nil {
		return nil, receipt, nil
	}
	parents := strings.Fields(ancestry)
	receipt.Effects = "partial"
	directChild := before.head == "" && len(parents) == 1 ||
		before.head != "" && len(parents) >= 2 && parents[1] == before.head
	if writeErr == nil && after.ref == before.ref && directChild && paths == before.staged {
		receipt.Effects = "committed"
	}
	return nil, receipt, nil
}

func readGitReview(ctx context.Context, req sdk.RepositoryRequest) (gitReviewState, error) {
	ref, head, err := gitHead(ctx, req.Root)
	if err != nil {
		return gitReviewState{}, err
	}
	staged, err := localGit(ctx, req.Root, "diff", "--cached", "--raw", "-z", "--no-abbrev",
		"--no-renames", "--no-ext-diff")
	if err != nil {
		return gitReviewState{}, err
	}
	conflicts, err := localGit(ctx, req.Root, "ls-files", "--unmerged", "-z")
	if err != nil {
		return gitReviewState{}, err
	}
	afterRef, afterHead, err := gitHead(ctx, req.Root)
	if err != nil {
		return gitReviewState{}, err
	}
	if ref != afterRef || head != afterHead {
		return gitReviewState{}, sdk.GitVersionConflict
	}
	files := make([]sdk.Change, 0)
	remaining := staged
	for remaining != "" {
		info, rest, ok := strings.Cut(remaining, "\x00")
		file, next, found := strings.Cut(rest, "\x00")
		fields := strings.Fields(info)
		if !ok || !found || len(fields) != 5 || file == "" {
			return gitReviewState{}, errors.New("invalid staged Git listing")
		}
		remaining = next
		if fields[4] == "U" {
			continue
		}
		files = append(files, sdk.Change{Path: file, Status: gitChangeLabel(fields[4][0]),
			Staged: true, Removed: fields[4] == "D"})
	}
	if len(files) > 1000 {
		return gitReviewState{}, errors.New("resource_exhausted")
	}
	sum := sha256.Sum256([]byte(req.Identity + "\x00" + ref + "\x00" + head + "\x00" + staged + "\x00" + conflicts))
	return gitReviewState{ref: ref, head: head, staged: staged, review: sdk.CommitReview{
		Branch:   strings.TrimPrefix(ref, "refs/heads/"),
		Revision: hex.EncodeToString(sum[:]), HasConflicts: conflicts != "",
		CanCommit: len(files) > 0 && conflicts == "", Files: files,
	}}, nil
}

func gitChangeLabel(code byte) string {
	switch code {
	case 'A':
		return "Added"
	case 'D':
		return "Deleted"
	case 'R':
		return "Renamed"
	default:
		return "Modified"
	}
}

func gitHead(ctx context.Context, root string) (string, string, error) {
	ref, err := localGit(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil && !gitExitStatus(err, 1) {
		return "", "", err
	}
	head, err := localGit(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil && !gitExitStatus(err, 1) {
		return "", "", err
	}
	ref, head = strings.TrimSpace(ref), strings.TrimSpace(head)
	if ref == "" && head == "" {
		return "", "", sdk.GitNotRepository
	}
	return ref, head, nil
}

func gitStage(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
	return gitChangeIndex(ctx, req, true)
}

func gitUnstage(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
	return gitChangeIndex(ctx, req, false)
}

func gitChangeIndex(ctx context.Context, req sdk.RepositoryRequest, stage bool) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
	if !gitFilePath(req.File) || filepath.ToSlash(req.File) != req.File || !utf8.ValidString(req.File) ||
		strings.ContainsRune(req.File, 0) || len(req.File) > 4096 {
		return nil, sdk.RepositoryStatus{}, sdk.GitInvalidPath
	}
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, sdk.RepositoryStatus{}, err
	}
	if err := checkGitEntry(req.Root, req.File); err != nil {
		return nil, sdk.RepositoryStatus{}, err
	}
	status, err := localGit(ctx, req.Root, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--", req.File)
	if err != nil {
		return nil, sdk.RepositoryStatus{}, err
	}
	item, _, found := strings.Cut(status, "\x00")
	if !found || len(item) < 4 || item[3:] != req.File {
		return nil, sdk.RepositoryStatus{}, sdk.GitMissing
	}
	var args []string
	if stage {
		if item[1] == ' ' {
			return nil, sdk.RepositoryStatus{}, sdk.GitMissing
		}
		args = []string{"add", "-A", "--", req.File}
	} else {
		if item[0] == ' ' || item[0] == '?' {
			return nil, sdk.RepositoryStatus{}, sdk.GitMissing
		}
		_, head, err := gitHead(ctx, req.Root)
		if err != nil {
			return nil, sdk.RepositoryStatus{}, err
		}
		if head == "" {
			args = []string{"rm", "--cached", "-f", "--", req.File}
		} else {
			args = []string{"restore", "--staged", "--", req.File}
		}
	}
	if _, err := localGit(ctx, req.Root, args...); err != nil {
		return nil, sdk.RepositoryStatus{}, err
	}
	_, refreshed, err := gitStatus(ctx, nil, req)
	if err != nil {
		refreshed.StatusProblem = err.Error()
	}
	return nil, refreshed, nil
}

func checkGitEntry(directory, file string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	parent := "."
	parts := strings.Split(file, "/")
	for i, part := range parts {
		parent = filepath.Join(parent, part)
		info, err := root.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			return nil // Git can stage a deletion or unstage a missing file.
		}
		if err != nil {
			return err
		}
		if i < len(parts)-1 && !info.IsDir() ||
			i == len(parts)-1 && !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return sdk.GitPermission
		}
	}
	return nil
}

type gitOutput struct {
	bytes.Buffer
	limit int
	full  bool
}

func (b *gitOutput) Write(p []byte) (int, error) {
	allowed := min(len(p), b.limit-b.Len())
	if allowed < len(p) {
		b.full = true
	}
	_, _ = b.Buffer.Write(p[:allowed])
	return len(p), nil
}

func localGit(ctx context.Context, root string, args ...string) (string, error) {
	command := append([]string{"--literal-pathspecs"}, args...)
	cmd := exec.CommandContext(ctx, "git", command...)
	configureGitProcess(cmd)
	cmd.Dir = root
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	cmd.WaitDelay = 2 * time.Second
	out, detail := gitOutput{limit: 128 << 10}, gitOutput{limit: 2048}
	cmd.Stdout, cmd.Stderr = &out, &detail
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("capability_unavailable")
		}
		if message := strings.TrimSpace(strings.ToValidUTF8(detail.String(), "�")); message != "" {
			return "", fmt.Errorf("%w: %s", err, message)
		}
		return "", err
	}
	if out.full {
		return "", errors.New("resource_exhausted")
	}
	return out.String(), nil
}

func gitExitStatus(err error, code int) bool {
	var status *exec.ExitError
	return errors.As(err, &status) && status.ExitCode() == code
}
