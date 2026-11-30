package gitworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type comparisonSource struct {
	sdk.GitSnapshotVersion
	tree  *object.Tree
	index *index.Index
}

func captureGitComparison(ctx context.Context, _ *mcp.CallToolRequest, req sdk.GitCaptureRequest) (*mcp.CallToolResult, sdk.GitComparisonPair, error) {
	var pair sdk.GitComparisonPair
	if !gitFilePath(req.File) || len(req.File) > 4096 || !filepath.IsAbs(req.Scratch) {
		return nil, pair, sdk.GitInvalidPath
	}
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, pair, err
	}
	repo, err := OpenWorktree(req.Root)
	if err != nil {
		return nil, pair, err
	}
	before, after, err := comparisonSources(ctx, repo, req.RepositoryRequest)
	if err != nil {
		return nil, pair, err
	}
	previous := req.File
	if req.Revision != "" {
		previous, err = previousCommitPath(ctx, before.tree, after.tree, req.File)
		if err != nil {
			return nil, pair, err
		}
	}
	pair.Before = captureComparisonSide(ctx, repo, before, req.Root, previous, filepath.Join(req.Scratch, "before"))
	pair.After = captureComparisonSide(ctx, repo, after, req.Root, req.File, filepath.Join(req.Scratch, "after"))
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, sdk.GitComparisonPair{}, err
	}
	return nil, pair, ctx.Err()
}

func comparisonSources(ctx context.Context, repo *git.Repository, req sdk.RepositoryRequest) (comparisonSource, comparisonSource, error) {
	missingCommit := comparisonSource{GitSnapshotVersion: sdk.GitSnapshotVersion{Kind: "commit"}}
	if req.Revision != "" {
		if !plumbing.IsHash(req.Revision) {
			return comparisonSource{}, comparisonSource{}, sdk.GitInvalidPath
		}
		commit, err := repo.CommitObject(plumbing.NewHash(req.Revision))
		if err != nil {
			return comparisonSource{}, comparisonSource{}, err
		}
		after, err := commitComparisonSource(commit)
		if err != nil || commit.NumParents() == 0 {
			return missingCommit, after, err
		}
		parent, err := commit.Parent(0)
		if err != nil {
			return comparisonSource{}, comparisonSource{}, err
		}
		before, err := commitComparisonSource(parent)
		return before, after, err
	}
	staged, err := indexComparisonSource(ctx, repo)
	if err != nil {
		return comparisonSource{}, comparisonSource{}, err
	}
	if !req.Staged {
		return staged, comparisonSource{GitSnapshotVersion: sdk.GitSnapshotVersion{Kind: "worktree"}}, nil
	}
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return missingCommit, staged, nil
	}
	if err != nil {
		return comparisonSource{}, comparisonSource{}, err
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return comparisonSource{}, comparisonSource{}, err
	}
	before, err := commitComparisonSource(commit)
	return before, staged, err
}

func commitComparisonSource(commit *object.Commit) (comparisonSource, error) {
	tree, err := commit.Tree()
	return comparisonSource{GitSnapshotVersion: sdk.GitSnapshotVersion{Kind: "commit", Revision: commit.Hash.String()}, tree: tree}, err
}

func indexComparisonSource(ctx context.Context, repo *git.Repository) (comparisonSource, error) {
	staged, err := repo.Storer.Index()
	if err != nil {
		return comparisonSource{}, err
	}
	entries := slices.Clone(staged.Entries)
	slices.SortFunc(entries, func(a, b *index.Entry) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return int(a.Stage - b.Stage)
	})
	hash := sha256.New()
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return comparisonSource{}, err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00%d\x00%s\x00", e.Name, e.Stage, e.Mode, e.Hash)
	}
	return comparisonSource{GitSnapshotVersion: sdk.GitSnapshotVersion{
		Kind: "index", Revision: hex.EncodeToString(hash.Sum(nil)),
	}, index: staged}, nil
}

func captureComparisonSide(ctx context.Context, repo *git.Repository, source comparisonSource, root, path, destination string) sdk.GitSnapshotSide {
	side := sdk.GitSnapshotSide{Version: source.GitSnapshotVersion, ComparisonSnapshot: sdk.ComparisonSnapshot{
		Path: path, Revision: source.Revision, State: "missing",
	}}
	data, err := source.read(ctx, repo, root, path, sdk.GitSnapshotBytes)
	if err == nil && data == nil {
		return side
	}
	if err == nil {
		err = writeComparisonBlob(destination, data)
	}
	if err != nil {
		side.State, side.Problem = "unavailable", err.Error()
		return side
	}
	side.State, side.Size, side.Object = "present", int64(len(data)), comparisonDigest(data)
	if source.Kind == "worktree" {
		side.Revision = side.Object
	}
	return side
}

func readGitComparisonAsset(ctx context.Context, _ *mcp.CallToolRequest, req sdk.GitComparisonAssetRequest) (*mcp.CallToolResult, sdk.GitComparisonAsset, error) {
	var result sdk.GitComparisonAsset
	if !gitFilePath(req.Path) || req.Limit <= 0 || req.Limit > sdk.GitSnapshotBytes ||
		req.Destination != "" && !filepath.IsAbs(req.Destination) {
		return nil, result, sdk.GitInvalidPath
	}
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, result, err
	}
	repo, err := OpenWorktree(req.Root)
	if err != nil {
		return nil, result, err
	}
	source := comparisonSource{GitSnapshotVersion: req.Version}
	switch req.Version.Kind {
	case "commit":
		if !plumbing.IsHash(req.Version.Revision) {
			return nil, result, sdk.GitMissing
		}
		commit, err := repo.CommitObject(plumbing.NewHash(req.Version.Revision))
		if err != nil {
			return nil, result, err
		}
		source, err = commitComparisonSource(commit)
		if err != nil {
			return nil, result, err
		}
	case "index":
		source, err = indexComparisonSource(ctx, repo)
		if err != nil {
			return nil, result, err
		}
		if source.Revision != req.Version.Revision {
			return nil, result, sdk.GitVersionConflict
		}
	case "worktree":
	default:
		return nil, result, sdk.GitInvalidPath
	}
	data, err := source.read(ctx, repo, req.Root, req.Path, req.Limit)
	if err != nil {
		return nil, result, err
	}
	if data == nil {
		return nil, result, sdk.GitMissing
	}
	result.Object, result.Size = comparisonDigest(data), int64(len(data))
	if req.ExpectedObject != "" && req.ExpectedObject != result.Object {
		return nil, sdk.GitComparisonAsset{}, sdk.GitVersionConflict
	}
	if err := VerifyWorktreeIdentity(req.Root, req.Identity); err != nil {
		return nil, sdk.GitComparisonAsset{}, err
	}
	if req.Destination != "" {
		err = writeComparisonBlob(req.Destination, data)
	}
	return nil, result, err
}

func (source comparisonSource) read(ctx context.Context, repo *git.Repository, root, path string, limit int) ([]byte, error) {
	if source.Kind == "worktree" {
		return readWorkingFile(root, path, func(file *os.File) ([]byte, error) {
			return readComparisonBytes(ctx, file, limit)
		})
	}
	var mode filemode.FileMode
	var hash plumbing.Hash
	if source.Kind == "index" {
		entry, err := source.index.Entry(path)
		if errors.Is(err, index.ErrEntryNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if entry.Stage != 0 {
			return nil, errors.New("the index contains an unresolved merge")
		}
		mode, hash = entry.Mode, entry.Hash
	} else {
		if source.tree == nil {
			return nil, nil
		}
		entry, err := source.tree.FindEntry(path)
		if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		mode, hash = entry.Mode, entry.Hash
	}
	if mode == filemode.Submodule {
		return readComparisonBytes(ctx, strings.NewReader("Subproject commit "+hash.String()+"\n"), limit)
	}
	if mode == filemode.Dir {
		return nil, nil
	}
	if !mode.IsRegular() && mode != filemode.Executable {
		return nil, errors.New("the Git entry is not a regular file")
	}
	blob, err := repo.BlobObject(hash)
	if err != nil {
		return nil, err
	}
	if blob.Size > int64(limit) {
		return nil, errors.New("the snapshot exceeds the comparison size limit")
	}
	reader, err := blob.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return readComparisonBytes(ctx, reader, limit)
}

type comparisonReader struct {
	context.Context
	io.Reader
}

func (r comparisonReader) Read(buf []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}

func readComparisonBytes(ctx context.Context, reader io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(comparisonReader{ctx, reader}, int64(limit)+1))
	if err == nil && len(data) > limit {
		err = errors.New("the snapshot exceeds the comparison size limit")
	}
	return data, err
}

func comparisonDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func writeComparisonBlob(destination string, data []byte) error {
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return errors.Join(err, out.Close())
}
