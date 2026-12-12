package gitproject

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

// Client invokes the typed Git command catalog on a selected MCP workspace.
type Client struct {
	Connection *remote.Client
	Workspace  remote.Workspace
	ViewID     string
	Generation string
	Backend    Backend
	Scope      string
}

func (c Client) call(ctx context.Context, action string, args, result any) error {
	err := c.Connection.CallOwnedTool(ctx, c.Backend.prefix()+action, c.Workspace, c.Generation, args, result)
	if err == nil {
		return nil
	}
	if errors.Is(err, remote.ErrPermission) {
		return ErrPermission
	}
	switch sdk.GitError(err.Error()) {
	case ErrInvalidPath, ErrPathTooLong, ErrMissing, ErrNotRepository, ErrVersionConflict, ErrProviderClosed, ErrStorage, sdk.GitStaleOwner, ErrSelectionTooLarge, sdk.GitHistoryLimit, sdk.GitBranchMissing:
		return sdk.GitError(err.Error())
	default:
		return err
	}
}

func (c Client) List(ctx context.Context) (List, error) {
	var result List
	err := c.call(ctx, "list_repositories", viewInput{c.ViewID}, &result)
	for i := range result.Repositories {
		result.Repositories[i].Backend = c.Backend.name()
	}
	return result, err
}

func (c Client) Inspect(ctx context.Context, root, directory string) (Candidate, error) {
	var result Candidate
	err := c.call(ctx, "inspect_directory", directoryInput{root, directory}, &result)
	result.Backend = c.Backend.name()
	return result, err
}

func (c Client) Register(ctx context.Context, root, directory string, expected Candidate) (Registered, error) {
	var result Registered
	args := registerInput{directoryInput: directoryInput{root, directory}, Expected: expected.review()}
	err := c.call(ctx, "register_repository", args, &result)
	result.Backend = c.Backend.name()
	return result, err
}

func (c Client) Discover(ctx context.Context) (DiscoveryPage, error) {
	result := DiscoveryPage{Repositories: []Discovered{}}
	seen := make(map[string]bool)
	var cursor *DiscoveryCursor
	for {
		var page DiscoveryPage
		if err := c.call(ctx, "discover_repositories", discoverInput{After: cursor}, &page); err != nil {
			return DiscoveryPage{}, err
		}
		for _, candidate := range page.Repositories {
			if !seen[candidate.Identity] {
				candidate.Backend = c.Backend.name()
				result.Repositories = append(result.Repositories, candidate)
				seen[candidate.Identity] = true
			}
		}
		result.Unreadable += page.Unreadable
		if page.Next == nil {
			sortDiscovered(result.Repositories)
			return result, nil
		}
		if cursor != nil && *page.Next == *cursor {
			return DiscoveryPage{}, ErrVersionConflict
		}
		cursor = page.Next
	}
}

func (c Client) RegisterMany(ctx context.Context, candidates []Candidate) (RegistrationBatch, error) {
	args := registerBatchInput{Expected: make([]registrationReview, len(candidates))}
	for i, candidate := range candidates {
		args.Expected[i] = candidate.review()
	}
	if err := args.validateSize(); err != nil {
		return RegistrationBatch{}, err
	}
	var result RegistrationBatch
	err := c.call(ctx, "register_repositories", args, &result)
	return result, err
}

func (c Client) Select(ctx context.Context, id string) error {
	var result library.LogicalView
	return c.call(ctx, "select_repository", repositoryViewInput{repositoryInput{id}, c.ViewID}, &result)
}

func (c Client) Remove(ctx context.Context, id string) (bool, error) {
	var result struct {
		Removed bool `json:"removed"`
	}
	err := c.call(ctx, "unregister_repository", repositoryInput{id}, &result)
	return result.Removed, err
}

func (c Client) Status(ctx context.Context, id, revision string) (sdk.RepositoryStatus, error) {
	var result sdk.RepositoryStatus
	if revision == "" {
		err := c.call(ctx, "status", repositoryInput{id}, &result)
		return result, err
	}
	if c.Backend == SVN {
		err := c.call(ctx, "commit_files", svnRevisionInput{c.svnScope(id), revision}, &result)
		return result, err
	}
	err := c.call(ctx, "commit_files", commitInput{repositoryInput{id}, revision}, &result)
	return result, err
}

func (c Client) History(ctx context.Context, id, cursor string, limit *int, ref ...string) (sdk.History, error) {
	var result sdk.History
	args := historyInput{repositoryInput: repositoryInput{id}, Cursor: cursor, Limit: limit}
	if len(ref) > 0 {
		args.Ref = ref[0]
	}
	if c.Backend == SVN {
		if args.Ref != "" {
			c.Scope = args.Ref
		}
		err := c.call(ctx, "history", svnHistoryInput{c.svnScope(id), cursor, limit}, &result)
		return result, err
	}
	err := c.call(ctx, "history", args, &result)
	return result, err
}

func (c Client) Branches(ctx context.Context, id, cursor string, limit *int) (sdk.GitBranches, error) {
	var result sdk.GitBranches
	err := c.call(ctx, sdk.GitBranchesAction, branchesInput{repositoryInput{id}, cursor, limit}, &result)
	return result, err
}

func (c Client) Diff(ctx context.Context, id, revision, file string, staged bool) (sdk.Difference, error) {
	var result sdk.Difference
	err := c.call(ctx, "diff", c.comparisonInput(id, revision, file, staged), &result)
	return result, err
}

func (c Client) comparisonInput(id, revision, file string, staged bool) any {
	if c.Backend == SVN {
		return svnDiffInput{c.svnScope(id), file, revision}
	}
	return gitComparisonInput(id, revision, file, staged)
}

func gitComparisonInput(id, revision, file string, staged bool) diffInput {
	baseline := "worktree"
	switch {
	case revision != "":
		baseline = "commit"
	case staged:
		baseline = "staged"
	}
	return diffInput{repositoryInput{id}, file, revision, baseline}
}

func (c Client) Compare(ctx context.Context, id, revision, file string, staged, dark bool) (sdk.ComparisonResult, [2][]byte, error) {
	var result sdk.ComparisonResult
	var pictures [2][]byte
	var args any = compareInput{gitComparisonInput(id, revision, file, staged), dark}
	if c.Backend == SVN {
		args = svnCompareInput{svnDiffInput{c.svnScope(id), file, revision}, dark}
	}
	err := c.call(ctx, "compare", args, &result)
	if err != nil || !result.Visual || result.PreviewID == "" {
		return result, pictures, err
	}
	var downloads sync.WaitGroup
	for index, part := range []struct {
		name string
		side *sdk.ComparisonSide
	}{{"before", &result.BeforeSide}, {"after", &result.AfterSide}} {
		if part.side.PreviewBytes == 0 {
			continue
		}
		downloads.Go(func() {
			data, err := c.comparisonPixels(ctx, id, result.PreviewID, part.name, part.side.PreviewBytes)
			if err != nil {
				part.side.Diagnostic, part.side.PreviewBytes = err.Error(), 0
				return
			}
			pictures[index] = data
		})
	}
	downloads.Wait()
	return result, pictures, ctx.Err()
}

func (c Client) comparisonPixels(ctx context.Context, repo, id, side string, size int) ([]byte, error) {
	if size < 1 || size > comparison.PreviewLimit {
		return nil, remote.ErrProtocol
	}
	data := make([]byte, 0, size)
	for len(data) < size {
		var chunk comparisonChunkResult
		req := readComparisonInput{repositoryInput{repo}, id, side, len(data)}
		if err := c.call(ctx, "read_comparison", req, &chunk); err != nil {
			return nil, err
		}
		part, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil || chunk.Next <= len(data) || chunk.Next != len(data)+len(part) || chunk.Next > size ||
			chunk.Done != (chunk.Next == size) || len(part) > comparisonChunk {
			return nil, remote.ErrProtocol
		}
		data = append(data, part...)
	}
	return data, nil
}

func (c Client) SetStaged(ctx context.Context, id, file string, staged bool) (sdk.RepositoryStatus, error) {
	var result sdk.RepositoryStatus
	action := "unstage"
	if staged {
		action = "stage"
	}
	err := c.call(ctx, action, stageInput{repositoryInput{id}, file}, &result)
	return result, err
}

func (c Client) PrepareCommit(ctx context.Context, id string) (sdk.CommitReview, error) {
	var result sdk.CommitReview
	err := c.call(ctx, "prepare_commit", repositoryInput{id}, &result)
	return result, err
}

func (c Client) Commit(ctx context.Context, requestID, id, revision, message string) (sdk.CommitReceipt, error) {
	var result sdk.CommitReceipt
	err := c.call(ctx, "commit", commitMessageInput{repositoryInput{id}, revision, message, requestID}, &result)
	return result, err
}

func (c Client) svnScope(id string) svnScopeInput {
	return svnScopeInput{repositoryInput{id}, c.Scope}
}

func (c Client) SVNScopes(ctx context.Context, id string) (sdk.SvnScopes, error) {
	var result sdk.SvnScopes
	err := c.call(ctx, "scopes", repositoryInput{id}, &result)
	return result, err
}

func (c Client) PrepareSVNCommit(ctx context.Context, id string, targets []sdk.SvnTarget) (sdk.CommitReview, error) {
	var result sdk.CommitReview
	err := c.call(ctx, "prepare_commit", svnReviewInput{repositoryInput{id}, targets}, &result)
	return result, err
}

func (c Client) CommitSVN(ctx context.Context, requestID, id, revision, message string, targets []sdk.SvnTarget) (sdk.CommitReceipt, error) {
	var result sdk.CommitReceipt
	err := c.call(ctx, "commit", svnCommitInput{svnReviewInput{repositoryInput{id}, targets}, revision, requestID, message}, &result)
	return result, err
}

func (c Client) AddSVN(ctx context.Context, id, requestID, revision, path string) (sdk.CommitReceipt, error) {
	var result sdk.CommitReceipt
	err := c.call(ctx, "add", svnAddInput{svnUpdateInput{repositoryInput{id}, revision, requestID}, path}, &result)
	return result, err
}

func (c Client) UpdateSVN(ctx context.Context, id, requestID, revision string) (sdk.CommitReceipt, error) {
	var result sdk.CommitReceipt
	err := c.call(ctx, "update", svnUpdateInput{repositoryInput{id}, revision, requestID}, &result)
	return result, err
}

func (c Client) SwitchSVN(ctx context.Context, id, requestID, revision, scope string) (sdk.CommitReceipt, error) {
	var result sdk.CommitReceipt
	err := c.call(ctx, "switch", svnSwitchInput{svnUpdateInput{repositoryInput{id}, revision, requestID}, scope}, &result)
	return result, err
}
