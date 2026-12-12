package gitworker

import (
	"cmp"
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxGraphCommits = 100_000
	maxGraphEdges   = 400_000
	maxBranchRefs   = 100_000
	// The MCP SDK can include both structured and escaped text results.
	historyPageBytes = sdk.FrameLimit / 4
)

type historySnapshot struct {
	branches sdk.GitBranches
	shallow  map[plumbing.Hash]bool
	revision string
}

func openHistoryWorktree(ctx context.Context, request sdk.RepositoryRequest) (*git.Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.Identity != "" {
		if err := VerifyWorktreeIdentity(request.Root, request.Identity); err != nil {
			return nil, err
		}
	}
	return OpenWorktree(request.Root)
}

func captureHistorySnapshot(ctx context.Context, repo *git.Repository, request sdk.RepositoryRequest, includeShallow bool) (historySnapshot, error) {
	result := historySnapshot{branches: sdk.GitBranches{Branches: []sdk.GitBranch{}}}
	raw, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil {
		return result, err
	}
	if raw.Type() == plumbing.SymbolicReference {
		result.branches.HeadState = "attached"
		result.branches.CheckedOutRef = raw.Target().String()
		head, err := repo.Head()
		switch {
		case errors.Is(err, plumbing.ErrReferenceNotFound):
			result.branches.HeadState = "unborn"
		case err != nil:
			return result, err
		default:
			result.branches.HeadOID = head.Hash().String()
		}
	} else {
		result.branches.HeadState = "detached"
		result.branches.HeadOID = raw.Hash().String()
	}
	refs, err := repo.References()
	if err != nil {
		return result, err
	}
	defer refs.Close()
	refBytes := 0
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ref.Type() != plumbing.HashReference {
			return nil
		}
		name := ref.Name().String()
		display, local := strings.CutPrefix(name, "refs/heads/")
		kind := "local"
		if !local {
			var remote bool
			display, remote = strings.CutPrefix(name, "refs/remotes/")
			if !remote {
				return nil
			}
			kind = "remote"
		}
		refBytes += len(name) + len(display)
		if len(result.branches.Branches) == maxBranchRefs || refBytes > 16<<20 {
			return sdk.GitHistoryLimit
		}
		result.branches.Branches = append(result.branches.Branches, sdk.GitBranch{
			Ref: name, Name: display, Kind: kind, TipOID: ref.Hash().String(),
		})
		return nil
	})
	if err != nil {
		return result, err
	}
	slices.SortFunc(result.branches.Branches, func(a, b sdk.GitBranch) int { return cmp.Compare(a.Ref, b.Ref) })
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00%s\x00%s\x00", request.Root, request.Identity,
		result.branches.HeadState, result.branches.CheckedOutRef, result.branches.HeadOID)
	for _, branch := range result.branches.Branches {
		fmt.Fprintf(digest, "%s\x00%s\x00", branch.Ref, branch.TipOID)
	}
	result.branches.Revision = hex.EncodeToString(digest.Sum(nil))
	if includeShallow {
		shallow, err := repo.Storer.Shallow()
		if err != nil {
			return result, err
		}
		if len(shallow) > maxGraphCommits {
			return result, sdk.GitHistoryLimit
		}
		slices.SortFunc(shallow, func(a, b plumbing.Hash) int { return slices.Compare(a[:], b[:]) })
		result.shallow = make(map[plumbing.Hash]bool, len(shallow))
		fmt.Fprintf(digest, "%s\x00", request.Ref)
		for _, oid := range shallow {
			if !result.shallow[oid] {
				digest.Write(oid[:])
				result.shallow[oid] = true
			}
		}
		result.revision = hex.EncodeToString(digest.Sum(nil))
	}
	return result, ctx.Err()
}

func historyPage(request sdk.RepositoryRequest, revision string) (int, int, error) {
	limit := defaultHistoryPage
	if request.Limit != nil {
		limit = *request.Limit
	}
	if limit < 1 || limit > 100 || len(request.Cursor) > 96 {
		return 0, 0, sdk.GitInvalidPath
	}
	if request.Cursor == "" {
		return 0, limit, nil
	}
	pinned, raw, ok := strings.Cut(request.Cursor, ":")
	offset, err := strconv.Atoi(raw)
	if !ok || err != nil || offset < 1 || offset > maxGraphCommits {
		return 0, 0, sdk.GitInvalidPath
	}
	if pinned != revision {
		return 0, 0, sdk.GitVersionConflict
	}
	return offset, limit, nil
}

func gitBranches(ctx context.Context, _ *mcp.CallToolRequest, request sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.GitBranches, error) {
	result, err := readBranches(ctx, request)
	return nil, result, err
}

func readBranches(ctx context.Context, request sdk.RepositoryRequest) (sdk.GitBranches, error) {
	repo, err := openHistoryWorktree(ctx, request)
	if err != nil {
		return sdk.GitBranches{}, err
	}
	snapshot, err := captureHistorySnapshot(ctx, repo, request, false)
	if err != nil {
		return sdk.GitBranches{}, err
	}
	result := snapshot.branches
	start, limit, err := historyPage(request, result.Revision)
	if err != nil {
		return sdk.GitBranches{}, err
	}
	all := result.Branches
	if start > len(all) {
		return sdk.GitBranches{}, sdk.GitInvalidPath
	}
	end := start
	budget := historyPageBytes
	for end < min(len(all), start+limit) {
		take, err := takeHistoryRecord(all[end], &budget, end == start)
		if err != nil {
			return sdk.GitBranches{}, err
		}
		if !take {
			break
		}
		end++
	}
	result.Branches = all[start:end]
	if end < len(all) {
		result.Cursor = result.Revision + ":" + strconv.Itoa(end)
	}
	latest, err := captureHistorySnapshot(ctx, repo, request, false)
	if err == nil && latest.branches.Revision != result.Revision {
		err = sdk.GitVersionConflict
	}
	return result, err
}

func takeHistoryRecord(record any, budget *int, first bool) (bool, error) {
	encoded, err := json.Marshal(record)
	if err != nil {
		return false, err
	}
	size := len(encoded) + 2
	if size > *budget {
		if first {
			return false, sdk.GitHistoryLimit
		}
		return false, nil
	}
	*budget -= size
	return true, nil
}

func readRefHistory(ctx context.Context, request sdk.RepositoryRequest) (sdk.History, error) {
	result := sdk.History{Commits: []sdk.Commit{}}
	if len(request.Ref) > 4096 || (request.Ref != "HEAD" && request.Ref != "all" &&
		!strings.HasPrefix(request.Ref, "refs/heads/") && !strings.HasPrefix(request.Ref, "refs/remotes/")) {
		return result, sdk.GitInvalidPath
	}
	repo, err := openHistoryWorktree(ctx, request)
	if err != nil {
		return result, err
	}
	snapshot, err := captureHistorySnapshot(ctx, repo, request, true)
	if err != nil {
		return result, err
	}
	result.Head, result.Revision, result.BranchRevision = snapshot.branches.HeadOID, snapshot.revision, snapshot.branches.Revision
	start, limit, err := historyPage(request, result.Revision)
	if err != nil {
		return result, err
	}
	roots, err := snapshot.roots(request.Ref)
	if err != nil {
		return result, err
	}
	order, err := orderedHistory(ctx, repo, snapshot, roots)
	if err != nil {
		return result, err
	}
	if start > len(order) {
		return result, sdk.GitInvalidPath
	}
	end := start
	budget := historyPageBytes
	for end < min(len(order), start+limit) {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		commit, err := repo.CommitObject(order[end])
		if err != nil {
			return result, err
		}
		oid := commit.Hash.String()
		stamp := commit.Author.When.Format(time.RFC3339)
		subject, _, _ := strings.Cut(commit.Message, "\n")
		row := sdk.Commit{OID: oid, Hash: oid, ShortOID: oid[:7], Subject: subject,
			Author: commit.Author.Name, Date: stamp, Time: stamp, Shallow: snapshot.shallow[commit.Hash]}
		if !row.Shallow {
			for _, parent := range commit.ParentHashes {
				row.ParentOIDs = append(row.ParentOIDs, parent.String())
			}
		}
		take, err := takeHistoryRecord(row, &budget, end == start)
		if err != nil {
			return result, err
		}
		if !take {
			break
		}
		result.Commits = append(result.Commits, row)
		end++
	}
	if end < len(order) {
		result.Cursor = result.Revision + ":" + strconv.Itoa(end)
	}
	latest, err := captureHistorySnapshot(ctx, repo, request, true)
	if err == nil && latest.revision != result.Revision {
		err = sdk.GitVersionConflict
	}
	return result, err
}

func (s historySnapshot) roots(ref string) ([]plumbing.Hash, error) {
	if ref == "HEAD" {
		if s.branches.HeadOID == "" {
			return nil, nil
		}
		return []plumbing.Hash{plumbing.NewHash(s.branches.HeadOID)}, nil
	}
	var roots []plumbing.Hash
	for _, branch := range s.branches.Branches {
		if ref == branch.Ref {
			return []plumbing.Hash{plumbing.NewHash(branch.TipOID)}, nil
		}
		if ref == "all" {
			roots = append(roots, plumbing.NewHash(branch.TipOID))
		}
	}
	if ref == "all" {
		return roots, nil
	}
	return nil, sdk.GitBranchMissing
}

type historyOrder struct {
	revision string
	commits  []plumbing.Hash
}

var historyIndexSlot = make(chan struct{}, 1)
var historyIndexes []historyOrder // Access is protected by historyIndexSlot.

func orderedHistory(ctx context.Context, repo *git.Repository, snapshot historySnapshot, roots []plumbing.Hash) ([]plumbing.Hash, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	select {
	case historyIndexSlot <- struct{}{}:
		defer func() { <-historyIndexSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for i, cached := range historyIndexes {
		if cached.revision == snapshot.revision {
			copy(historyIndexes[1:i+1], historyIndexes[:i])
			historyIndexes[0] = cached
			return cached.commits, nil
		}
	}
	order, err := buildHistoryOrder(ctx, repo, snapshot.shallow, roots)
	if err != nil {
		return nil, err
	}
	if len(historyIndexes) == 2 {
		historyIndexes = historyIndexes[:1]
	}
	historyIndexes = append(historyIndexes, historyOrder{})
	copy(historyIndexes[1:], historyIndexes)
	historyIndexes[0] = historyOrder{revision: snapshot.revision, commits: order}
	return order, nil
}

type graphCommit struct {
	id       plumbing.Hash
	parents  []plumbing.Hash
	stamp    int64
	children int
}

type graphReady []*graphCommit

func (q graphReady) Len() int { return len(q) }
func (q graphReady) Less(i, j int) bool {
	if q[i].stamp != q[j].stamp {
		return q[i].stamp > q[j].stamp
	}
	return slices.Compare(q[i].id[:], q[j].id[:]) < 0
}
func (q graphReady) Swap(i, j int)   { q[i], q[j] = q[j], q[i] }
func (q *graphReady) Push(value any) { *q = append(*q, value.(*graphCommit)) }
func (q *graphReady) Pop() any {
	last := len(*q) - 1
	value := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	return value
}

func buildHistoryOrder(ctx context.Context, repo *git.Repository, shallow map[plumbing.Hash]bool, roots []plumbing.Hash) ([]plumbing.Hash, error) {
	nodes := make(map[plumbing.Hash]*graphCommit)
	pending := make([]*graphCommit, 0, len(roots))
	enqueue := func(id plumbing.Hash) *graphCommit {
		if node := nodes[id]; node != nil {
			return node
		}
		node := &graphCommit{id: id}
		nodes[id] = node
		pending = append(pending, node)
		return node
	}
	for _, root := range roots {
		enqueue(root)
	}
	edges := 0
	for len(pending) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(nodes) > maxGraphCommits || edges > maxGraphEdges {
			return nil, sdk.GitHistoryLimit
		}
		last := len(pending) - 1
		node := pending[last]
		pending = pending[:last]
		commit, err := repo.CommitObject(node.id)
		if err != nil {
			return nil, err
		}
		node.stamp = commit.Committer.When.Unix()
		if !shallow[node.id] {
			node.parents = commit.ParentHashes
			edges += len(node.parents)
			if edges > maxGraphEdges {
				return nil, sdk.GitHistoryLimit
			}
			for _, parent := range node.parents {
				enqueue(parent).children++
			}
		}
	}
	var ready graphReady
	for _, node := range nodes {
		if node.children == 0 {
			ready = append(ready, node)
		}
	}
	heap.Init(&ready)
	order := make([]plumbing.Hash, 0, len(nodes))
	for len(ready) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node := heap.Pop(&ready).(*graphCommit)
		order = append(order, node.id)
		for _, id := range node.parents {
			parent := nodes[id]
			parent.children--
			if parent.children == 0 {
				heap.Push(&ready, parent)
			}
		}
	}
	if len(order) != len(nodes) {
		return nil, errors.New("Git history has an invalid parent graph")
	}
	return order, nil
}
