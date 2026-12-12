package gitproject

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const CompareTool = toolPrefix + "compare"
const ReadComparisonTool = toolPrefix + "read_comparison"
const comparisonChunk = 160 << 10

type compareInput struct {
	diffInput
	Dark bool `json:"dark,omitempty" jsonschema:"use the dark application palette for artboards"`
}

type readComparisonInput struct {
	repositoryInput
	ID     string `json:"preview_id" jsonschema:"preview ID returned by compare"`
	Side   string `json:"side" jsonschema:"before or after"`
	Offset int    `json:"offset" jsonschema:"next byte offset from the preceding response, starting at zero"`
}

type comparisonChunkResult struct {
	Data string `json:"data" jsonschema:"base64 encoded PNG bytes"`
	Next int    `json:"next"`
	Done bool   `json:"done"`
}

type gitComparisons struct {
	service comparison.Service
	mu      sync.Mutex
	slots   chan struct{}
	saved   []savedComparison
}

type savedComparison struct {
	id, repo string
	expires  time.Time
	owner    sdk.OwnerRef
	pixels   [2][]byte
}

func registerComparisonTools(server *mcp.Server, p Projects) {
	mcp.AddTool(server, &mcp.Tool{Name: CompareTool, Description: "Compare two captured Git resource versions and prepare Visual and Text representations."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in compareInput) (*mcp.CallToolResult, sdk.ComparisonResult, error) {
			result, err := p.compare(ctx, in)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Captured Git comparison"}}}, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: ReadComparisonTool, Description: "Read a bounded PNG chunk for one side of a live Git comparison."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in readComparisonInput) (*mcp.CallToolResult, comparisonChunkResult, error) {
			result, err := p.readComparison(ctx, in)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Git comparison PNG chunk"}}}, result, err
		})
}

func (p Projects) compare(ctx context.Context, in compareInput) (sdk.ComparisonResult, error) {
	return p.compareResource(ctx, in.diffInput, "", in.Dark)
}

func (p Projects) compareResource(ctx context.Context, in diffInput, scope string, dark bool) (sdk.ComparisonResult, error) {
	if !in.valid() || len(in.Path) > 4096 {
		return sdk.ComparisonResult{}, ErrInvalidPath
	}
	ctx, finish, err := p.workspaceWork(ctx)
	if err != nil {
		return sdk.ComparisonResult{}, err
	}
	defer finish()
	repo, err := p.Locate(ctx, in.RepositoryID)
	if err != nil {
		return sdk.ComparisonResult{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	capture, endCapture := context.WithTimeout(ctx, 27*time.Second)
	defer endCapture()
	task := p.Session.StartTask(ctx, tasks.Spec{Kind: string(p.backend.name()) + ".compare", Target: in.Path, Phase: "queued"}, cancel)
	defer task.Finish()
	select {
	case p.comparisons.slots <- struct{}{}:
		defer func() { <-p.comparisons.slots }()
	case <-capture.Done():
		return sdk.ComparisonResult{}, capture.Err()
	}
	task.Update("preparing", 0, 0)
	scratch, err := os.MkdirTemp("", "gasset-git-comparison-")
	if err != nil {
		return sdk.ComparisonResult{}, err
	}
	defer os.RemoveAll(scratch)
	args := sdk.GitCaptureRequest{
		RepositoryRequest: sdk.RepositoryRequest{Root: repo.RootPath, Identity: repo.Identity, File: in.Path,
			Revision: in.OID, Staged: in.Baseline == "staged"},
		Scratch: scratch,
	}
	driver := p.driver()
	if p.backend == SVN {
		args.SVN = &sdk.SvnRequest{Scope: scope}
	}
	args.RepositoryRequest = driver.request(p, args.RepositoryRequest)
	var pair sdk.GitComparisonPair
	if err := p.Providers.CallOwned(capture, p.owner(), driver.action(sdk.GitCaptureComparison), args, &pair, false); err != nil {
		return sdk.ComparisonResult{}, err
	}
	beforeKind, afterKind := "index", "worktree"
	if in.Baseline == "staged" {
		beforeKind, afterKind = "commit", "index"
	} else if in.Baseline == "commit" {
		beforeKind, afterKind = "commit", "commit"
	}
	if p.backend == SVN {
		beforeKind, afterKind = "svn_base", "worktree"
		if in.OID != "" {
			beforeKind, afterKind = "svn_revision", "svn_revision"
		}
	}
	expectedBefore := in.Path
	if in.OID != "" && pair.Before.Path != in.Path {
		var status sdk.RepositoryStatus
		request := sdk.RepositoryRequest{Revision: in.OID, File: in.Path, SVN: args.SVN}
		if err := p.callRepository(capture, repo, "status", request, &status, false); err != nil {
			return sdk.ComparisonResult{}, err
		}
		for _, row := range status.Changes {
			if row.Path == in.Path && row.PreviousPath == pair.Before.Path {
				expectedBefore = row.PreviousPath
				break
			}
		}
	}
	if pair.Before.Path != expectedBefore || pair.After.Path != in.Path ||
		pair.Before.Version.Kind != beforeKind || pair.After.Version.Kind != afterKind ||
		in.OID != "" && !strings.EqualFold(in.OID, pair.After.Version.Revision) {
		return sdk.ComparisonResult{}, ErrVersionConflict
	}
	before := p.comparisonSnapshot(capture, repo, scratch, "before", pair.Before)
	after := p.comparisonSnapshot(capture, repo, scratch, "after", pair.After)
	task.Update("rendering", 0, 0)
	result, pixels, owner, err := p.comparisons.service.Compare(capture, p.Providers, p.Session.Scope(), before, after, dark)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		result.Diagnostic = "the visual comparison took too long"
		err = nil
	}
	if err == nil {
		err = p.ready(ctx)
	}
	if err != nil {
		return sdk.ComparisonResult{}, err
	}
	if len(pixels[0])+len(pixels[1]) > 0 {
		result.PreviewID = p.comparisons.save(repo.ID, owner, pixels)
	}
	if pair.Properties != "" {
		result.Properties, result.Text = pair.Properties, true
	}
	return result, nil
}

func (p Projects) comparisonSnapshot(ctx context.Context, repo Registered, scratch, slot string, side sdk.GitSnapshotSide) comparison.Snapshot {
	snapshot := comparison.Snapshot{ComparisonSide: sdk.ComparisonSide{
		ComparisonSnapshot: side.ComparisonSnapshot, Diagnostic: side.Problem,
	}}
	if side.State != "present" {
		return snapshot
	}
	root := library.Root{Path: scratch}
	body, err := checkedComparisonBlob(ctx, root, slot, sdk.GitSnapshotBytes, side.Size, side.Object)
	if err != nil {
		snapshot.State, snapshot.Diagnostic = "unavailable", err.Error()
		return snapshot
	}
	snapshot.Body = body
	pinned := map[string]string{side.Path: side.Object}
	request := sdk.GitComparisonAssetRequest{
		Root: repo.RootPath, Identity: repo.Identity, Version: side.Version,
	}
	action := p.driver().action(sdk.GitReadComparisonAsset)
	if p.backend == SVN {
		request.SVN = &sdk.SvnRequest{Roots: p.mountPaths()}
	}
	snapshot.ReadAsset = func(ctx context.Context, rootID, source string, limit int) ([]byte, error) {
		path, err := p.comparisonAssetPath(repo, rootID, source)
		if err != nil {
			return nil, err
		}
		stage, err := os.MkdirTemp(scratch, "asset-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stage)
		req := request
		req.Path, req.Destination, req.Limit = path, filepath.Join(stage, "asset"), min(limit, sdk.GitSnapshotBytes)
		req.ExpectedObject = pinned[path]
		var output sdk.GitComparisonAsset
		if err := p.Providers.CallOwned(ctx, p.owner(), action, req, &output, false); err != nil {
			return nil, err
		}
		data, err := checkedComparisonBlob(ctx, library.Root{Path: stage}, "asset", req.Limit, output.Size, output.Object)
		if err == nil {
			pinned[path] = output.Object
		}
		return data, err
	}
	if side.Version.Kind == "worktree" || side.Version.Kind == "svn_base" {
		snapshot.Check = func(ctx context.Context) error {
			for path, object := range pinned {
				req := request
				req.Path, req.ExpectedObject, req.Limit = path, object, sdk.GitSnapshotBytes
				var result sdk.GitComparisonAsset
				if err := p.Providers.CallOwned(ctx, p.owner(), action, req, &result, false); err != nil {
					return fmt.Errorf("worktree version changed during comparison: %w", err)
				}
			}
			return nil
		}
	}
	return snapshot
}

func checkedComparisonBlob(ctx context.Context, root library.Root, file string, limit int, size int64, object string) ([]byte, error) {
	data, err := root.ReadBounded(ctx, file, limit)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != size || hex.EncodeToString(digest[:]) != object {
		return nil, ErrVersionConflict
	}
	return data, nil
}

func (p Projects) comparisonAssetPath(repo Registered, rootID, source string) (string, error) {
	if rootID == "" {
		rootID = repo.RootID
	}
	source = filepath.FromSlash(source)
	if !filepath.IsLocal(source) {
		return "", ErrInvalidPath
	}
	for _, root := range p.Session.Workspace.Roots {
		if root.ID == rootID {
			value, err := filepath.Rel(repo.RootPath, filepath.Join(root.Path, source))
			if err == nil && filepath.IsLocal(value) && value != "." {
				return filepath.ToSlash(value), nil
			}
			break
		}
	}
	return "", errors.New("the asset is outside the captured repository")
}

func (c *gitComparisons) save(repo string, owner sdk.OwnerRef, pixels [2][]byte) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.saved = slices.DeleteFunc(c.saved, func(item savedComparison) bool { return now.After(item.expires) })
	used := len(pixels[0]) + len(pixels[1])
	for _, entry := range c.saved {
		used += len(entry.pixels[0]) + len(entry.pixels[1])
	}
	for len(c.saved) >= 6 || used > 64<<20 {
		used -= len(c.saved[0].pixels[0]) + len(c.saved[0].pixels[1])
		c.saved = slices.Delete(c.saved, 0, 1)
	}
	id := rand.Text()
	c.saved = append(c.saved, savedComparison{id: id, repo: repo, expires: now.Add(2 * time.Minute), owner: owner, pixels: pixels})
	return id
}

func (p Projects) readComparison(ctx context.Context, input readComparisonInput) (comparisonChunkResult, error) {
	index := 0
	if input.Side == "after" {
		index = 1
	} else if input.Side != "before" {
		return comparisonChunkResult{}, ErrInvalidPath
	}
	if _, err := p.Locate(ctx, input.RepositoryID); err != nil {
		return comparisonChunkResult{}, err
	}
	c := p.comparisons
	c.mu.Lock()
	now := time.Now()
	c.saved = slices.DeleteFunc(c.saved, func(item savedComparison) bool { return now.After(item.expires) })
	var item savedComparison
	for _, saved := range c.saved {
		if saved.id == input.ID && saved.repo == input.RepositoryID {
			item = saved
			break
		}
	}
	c.mu.Unlock()
	if item.id == "" || !comparison.OwnerCurrent(p.Providers, item.owner) {
		return comparisonChunkResult{}, ErrVersionConflict
	}
	png := item.pixels[index]
	if input.Offset < 0 || input.Offset >= len(png) {
		return comparisonChunkResult{}, ErrInvalidPath
	}
	next := min(input.Offset+comparisonChunk, len(png))
	return comparisonChunkResult{Data: base64.StdEncoding.EncodeToString(png[input.Offset:next]), Next: next, Done: next == len(png)}, ctx.Err()
}
