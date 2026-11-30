package gitworker

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const maxHistoryOffset = 1_000_000
const defaultHistoryPage = 40

// ReadHistory returns a page pinned to the worktree's current HEAD.
func ReadHistory(ctx context.Context, request sdk.RepositoryRequest) (sdk.History, error) {
	if request.Ref != "" {
		return readRefHistory(ctx, request)
	}
	result := sdk.History{Commits: []sdk.Commit{}}
	limit := defaultHistoryPage
	if request.Limit != nil {
		limit = *request.Limit
	}
	if limit < 1 || limit > 100 || len(request.Cursor) > 96 {
		return result, sdk.GitInvalidPath
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if request.Identity != "" {
		if err := VerifyWorktreeIdentity(request.Root, request.Identity); err != nil {
			return result, err
		}
	}
	repo, err := OpenWorktree(request.Root)
	if err != nil {
		return result, err
	}
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		if request.Cursor != "" {
			return result, sdk.GitVersionConflict
		}
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Head = head.Hash().String()
	offset := 0
	if request.Cursor != "" {
		cursorHead, raw, found := strings.Cut(request.Cursor, ":")
		if !found {
			return result, sdk.GitInvalidPath
		}
		if cursorHead != result.Head {
			return result, sdk.GitVersionConflict
		}
		value, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || value > maxHistoryOffset {
			return result, sdk.GitInvalidPath
		}
		offset = int(value)
	}
	commits, err := repo.Log(&git.LogOptions{From: head.Hash(), Order: git.LogOrderCommitterTime})
	if err != nil {
		return result, err
	}
	defer commits.Close()
	for index := 0; index <= offset+limit; index++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		commit, err := commits.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return result, err
		}
		if index < offset {
			continue
		}
		if len(result.Commits) == limit {
			if index <= maxHistoryOffset {
				result.Cursor = result.Head + ":" + strconv.Itoa(index)
			}
			break
		}
		subject, _, _ := strings.Cut(commit.Message, "\n")
		oid, stamp := commit.Hash.String(), commit.Author.When.Format(time.RFC3339)
		result.Commits = append(result.Commits, sdk.Commit{Hash: oid, OID: oid, ShortOID: oid[:7],
			Subject: subject, Author: commit.Author.Name, Date: stamp, Time: stamp})
	}
	return result, nil
}
