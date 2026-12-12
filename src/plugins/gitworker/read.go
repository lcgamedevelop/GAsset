package gitworker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type statusStore struct {
	storage.Storer
	staged *index.Index
}

func (s statusStore) Index() (*index.Index, error) {
	return s.staged, nil
}

func gitStatus(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
	result := sdk.RepositoryStatus{Changes: []sdk.Change{}}
	if req.Identity != "" {
		if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
			return nil, result, err
		}
	}
	repo, err := OpenWorktree(req.Root)
	if err != nil {
		return nil, result, err
	}
	if req.Revision != "" {
		commit, err := repo.CommitObject(plumbing.NewHash(req.Revision))
		if err != nil {
			return nil, result, err
		}
		changes, err := commitPathChanges(ctx, commit)
		if err != nil {
			return nil, result, err
		}
		if req.File != "" {
			if !gitFilePath(req.File) {
				return nil, result, sdk.GitInvalidPath
			}
			for _, change := range changes {
				if change.Path == req.File {
					result.Changes = append(result.Changes, change)
					break
				}
			}
			return nil, result, ctx.Err()
		}
		result.Truncated = len(changes) > 500
		result.Changes = changes[:min(len(changes), 500)]
		return nil, result, nil
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, result, err
	}
	if head, err := repo.Head(); err == nil {
		result.Branch = head.Name().Short()
		result.Head = head.Hash().String()
	} else if head, err := repo.Storer.Reference(plumbing.HEAD); err == nil {
		result.Branch = head.Target().Short()
	}
	staged, err := repo.Storer.Index()
	if err != nil {
		return nil, result, err
	}
	// Both status comparisons and placeholder checks use one index snapshot.
	repo.Storer = statusStore{Storer: repo.Storer, staged: staged}
	status, err := statusWorktree(ctx, worktree, staged)
	if err != nil {
		return nil, result, err
	}
	normalizeSymlinkPlaceholders(ctx, repo, req.Root, staged, status)
	for file, change := range status {
		if change.Worktree != git.Unmodified {
			result.Changes = append(result.Changes, sdk.Change{
				Path: file, Status: statusLabel(change.Worktree), Removed: change.Worktree == git.Deleted,
			})
		}
		if change.Staging != git.Unmodified && change.Staging != git.Untracked {
			result.Changes = append(result.Changes, sdk.Change{
				Path: file, Status: statusLabel(change.Staging), Removed: change.Staging == git.Deleted, Staged: true,
			})
		}
	}
	slices.SortFunc(result.Changes, func(a, b sdk.Change) int {
		if a.Staged != b.Staged {
			if a.Staged {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Path, b.Path)
	})
	result.Truncated = len(result.Changes) > 500
	result.Changes = result.Changes[:min(len(result.Changes), 500)]
	return nil, result, ctx.Err()
}

func statusLabel(status git.StatusCode) string {
	switch status {
	case git.Untracked:
		return "Untracked"
	case git.Added:
		return "Added"
	case git.Deleted:
		return "Deleted"
	case git.Renamed:
		return "Renamed"
	default:
		return "Modified"
	}
}

func gitHistory(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.History, error) {
	result, err := ReadHistory(ctx, req)
	return nil, result, err
}

func gitDiff(ctx context.Context, _ *mcp.CallToolRequest, req sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.Difference, error) {
	result := sdk.Difference{}
	if !gitFilePath(req.File) {
		return nil, result, errors.New("select a file in the repository")
	}
	if req.Identity != "" {
		if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
			return nil, sdk.Difference{}, err
		}
	}
	repo, err := OpenWorktree(req.Root)
	if err != nil {
		return nil, result, err
	}
	var before, after []byte
	if req.Revision != "" {
		commit, err := repo.CommitObject(plumbing.NewHash(req.Revision))
		if err != nil {
			return nil, result, err
		}
		after, err = committedFile(commit, req.File)
		if err == nil && commit.NumParents() > 0 {
			var parent *object.Commit
			parent, err = commit.Parent(0)
			if err == nil {
				oldTree, treeErr := parent.Tree()
				if treeErr != nil {
					return nil, result, treeErr
				}
				newTree, treeErr := commit.Tree()
				if treeErr != nil {
					return nil, result, treeErr
				}
				previous, pathErr := previousCommitPath(ctx, oldTree, newTree, req.File)
				if pathErr != nil {
					return nil, result, pathErr
				}
				before, err = committedFile(parent, previous)
			}
		}
	} else if req.Staged {
		if head, e := repo.Head(); e == nil {
			commit, e := repo.CommitObject(head.Hash())
			if e != nil {
				return nil, result, e
			}
			before, err = committedFile(commit, req.File)
		}
		if err == nil {
			after, err = indexedFile(repo, req.File)
		}
	} else {
		before, err = indexedFile(repo, req.File)
		if err == nil {
			after, err = workingFile(req.Root, req.File)
		}
	}
	if err != nil {
		return nil, result, err
	}
	if bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(after, 0) >= 0 {
		result.Binary = true
	} else {
		result.Before, result.After = string(before), string(after)
	}
	return nil, result, ctx.Err()
}

func gitFilePath(file string) bool {
	if !filepath.IsLocal(filepath.FromSlash(file)) || file == "." || path.Clean(file) != file {
		return false
	}
	for _, component := range strings.Split(filepath.ToSlash(file), "/") {
		if strings.EqualFold(strings.TrimRight(component, " ."), ".git") {
			return false
		}
	}
	return true
}

func indexedFile(repo *git.Repository, path string) ([]byte, error) {
	staged, err := repo.Storer.Index()
	if err != nil {
		return nil, err
	}
	entry, err := staged.Entry(path)
	if errors.Is(err, index.ErrEntryNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	blob, err := repo.BlobObject(entry.Hash)
	if err != nil {
		return nil, err
	}
	reader, err := blob.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return boundedDiff(reader)
}

func committedFile(commit *object.Commit, path string) ([]byte, error) {
	tree, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	if entry, err := tree.FindEntry(path); err == nil && entry.Mode == filemode.Submodule {
		return []byte("Subproject commit " + entry.Hash.String() + "\n"), nil
	}
	file, err := commit.File(path)
	if errors.Is(err, object.ErrFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	reader, err := file.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return boundedDiff(reader)
}

func workingFile(directory, path string) ([]byte, error) {
	return readWorkingFile(directory, path, func(file *os.File) ([]byte, error) { return boundedDiff(file) })
}

func readWorkingFile(directory, path string, read func(*os.File) ([]byte, error)) ([]byte, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	parts := strings.Split(path, "/")
	current := "."
	var info os.FileInfo
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err = root.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if index < len(parts)-1 && !info.IsDir() || index == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, errors.New("file is not a regular entry in the worktree")
		}
	}
	file, err := root.Open(filepath.FromSlash(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameWorktreeRevision(info, opened) {
		return nil, errors.New("worktree file changed while opening its diff")
	}
	data, err := read(file)
	if err != nil {
		return nil, err
	}
	currentInfo, err := root.Lstat(filepath.FromSlash(path))
	if err != nil || !sameWorktreeRevision(opened, currentInfo) {
		return nil, sdk.GitVersionConflict
	}
	return data, nil
}

func sameWorktreeRevision(before, after os.FileInfo) bool {
	return after.Mode().IsRegular() && os.SameFile(before, after) &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func boundedDiff(reader io.Reader) ([]byte, error) {
	const limit = 72 << 10
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if len(data) > limit {
		return nil, errors.New("file exceeds the text diff limit")
	}
	return data, err
}
