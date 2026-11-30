package gitworker

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
)

func normalizeSymlinkPlaceholders(ctx context.Context, repo *git.Repository, directory string, staged *index.Index, status git.Status) {
	if len(status) == 0 || ctx.Err() != nil {
		return
	}
	var unchanged []*git.FileStatus
	for _, entry := range staged.Entries {
		change := status[entry.Name]
		if entry.Mode != filemode.Symlink || entry.Stage != 0 || change == nil ||
			change.Worktree != git.Modified || !gitFilePath(entry.Name) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if matchesIndexedLink(ctx, directory, entry) {
			unchanged = append(unchanged, change)
		}
	}
	if len(unchanged) == 0 || !checkoutUsesLinkPlaceholders(ctx, repo, directory) {
		return
	}
	for _, change := range unchanged {
		change.Worktree = git.Unmodified
	}
}

func matchesIndexedLink(ctx context.Context, directory string, entry *index.Entry) bool {
	hash, err := readWorkingFile(directory, entry.Name, func(file *os.File) ([]byte, error) {
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		hasher := plumbing.NewHasher(plumbing.BlobObject, info.Size())
		for remaining := info.Size(); remaining > 0; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			copied, err := io.CopyN(hasher.Hash, file, min(remaining, 1<<20))
			if err != nil {
				return nil, err
			}
			remaining -= copied
		}
		sum := hasher.Sum()
		return sum[:], nil
	})
	return err == nil && bytes.Equal(hash, entry.Hash[:])
}

func checkoutUsesLinkPlaceholders(ctx context.Context, repo *git.Repository, directory string) bool {
	value, err := localGit(ctx, directory, "config", "--type=bool", "--get", "core.symlinks")
	if err == nil {
		return strings.TrimSpace(value) == "false"
	}
	if ctx.Err() != nil || gitExitStatus(err, 1) {
		return false
	}
	// Standard checkouts record the setting in the repository configuration.
	cfg, err := repo.Config()
	if err != nil {
		return false
	}
	raw := cfg.Raw
	extensions := raw.Section("extensions")
	if raw.HasSection("include") || raw.HasSection("includeIf") ||
		extensions.HasOption("worktreeConfig") && !isFalseGitOption(extensions.Option("worktreeConfig")) {
		return false
	}
	return isFalseGitOption(raw.Section("core").Option("symlinks"))
}

func isFalseGitOption(value string) bool {
	switch strings.ToLower(value) {
	case "false", "no", "off", "0":
		return true
	}
	return false
}
