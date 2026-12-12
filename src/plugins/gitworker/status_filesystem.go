package gitworker

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-billy/v5"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/format/index"
)

type statusFilesystem struct {
	billy.Filesystem
	ctx     context.Context
	ignores gitignore.Matcher
	tracked map[string]bool
}

func statusWorktree(ctx context.Context, worktree *git.Worktree, staged *index.Index) (git.Status, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fs := statusFilesystem{Filesystem: worktree.Filesystem, ctx: ctx}
	patterns, err := gitignore.ReadPatterns(fs, nil)
	if err == nil && len(patterns)+len(worktree.Excludes) > 0 {
		fs.ignores = gitignore.NewMatcher(append(patterns, worktree.Excludes...))
		fs.tracked = make(map[string]bool)
		for _, entry := range staged.Entries {
			// A directory can be a tracked submodule or contain a force-added file.
			for name := entry.Name; name != "." && !fs.tracked[name]; name = path.Dir(name) {
				fs.tracked[name] = true
			}
		}
	}
	view := *worktree
	view.Filesystem = fs
	return view.Status()
}

func (fs statusFilesystem) ReadDir(directory string) ([]os.FileInfo, error) {
	if err := fs.ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := fs.Filesystem.ReadDir(directory)
	if err != nil || fs.ignores == nil {
		return entries, err
	}
	directory = filepath.ToSlash(filepath.Clean(directory))
	var prefix []string
	if directory != "." {
		prefix = strings.Split(directory, "/")
	}
	return slices.DeleteFunc(entries, func(info os.FileInfo) bool {
		return info.IsDir() && !fs.tracked[path.Join(directory, info.Name())] &&
			fs.ignores.Match(append(prefix, info.Name()), true)
	}), nil
}
