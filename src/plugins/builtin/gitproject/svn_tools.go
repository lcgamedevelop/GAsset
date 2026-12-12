package gitproject

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/gitworker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const svnToolPrefix = "gasset.svn."
const (
	SVNStatusTool         = svnToolPrefix + "status"
	SVNDiscoverTool       = svnToolPrefix + "discover_repositories"
	SVNRegisterManyTool   = svnToolPrefix + "register_repositories"
	SVNCommitTool         = svnToolPrefix + "commit"
	SVNCompareTool        = svnToolPrefix + "compare"
	SVNReadComparisonTool = svnToolPrefix + "read_comparison"
)

var svnTools = []string{
	svnToolPrefix + "list_repositories", svnToolPrefix + "inspect_directory", SVNDiscoverTool,
	svnToolPrefix + "locate_repository", svnToolPrefix + "select_repository",
	svnToolPrefix + "register_repository", SVNRegisterManyTool, svnToolPrefix + "unregister_repository",
	SVNStatusTool, svnToolPrefix + "scopes", svnToolPrefix + "history", svnToolPrefix + "commit_files",
	svnToolPrefix + "diff", SVNCompareTool, SVNReadComparisonTool, svnToolPrefix + "prepare_commit",
	SVNCommitTool, svnToolPrefix + "add", svnToolPrefix + "update", svnToolPrefix + "switch",
}

type svnScopeInput struct {
	repositoryInput
	Scope string `json:"scope_id,omitempty" jsonschema:"scope returned by scopes, defaults to current"`
}

type svnHistoryInput struct {
	svnScopeInput
	Cursor string `json:"cursor,omitempty" jsonschema:"continuation from the preceding history page"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"page size from 1 to 100, defaults to 40"`
}

type svnRevisionInput struct {
	svnScopeInput
	Revision string `json:"revision" jsonschema:"positive decimal revision from history"`
}

type svnDiffInput struct {
	svnScopeInput
	Path     string `json:"path" jsonschema:"path relative to the working-copy or historical scope root"`
	Revision string `json:"revision,omitempty" jsonschema:"positive decimal revision, or omit for working-copy changes"`
}

func (in svnDiffInput) request() sdk.RepositoryRequest {
	return sdk.RepositoryRequest{File: in.Path, Revision: in.Revision, SVN: &sdk.SvnRequest{Scope: in.Scope}}
}

type svnCompareInput struct {
	svnDiffInput
	Dark bool `json:"dark,omitempty"`
}

type svnReviewInput struct {
	repositoryInput
	Targets []sdk.SvnTarget `json:"targets" jsonschema:"explicit working-copy targets and subtree inclusions"`
}

type svnCommitInput struct {
	svnReviewInput
	Revision  string `json:"revision" jsonschema:"review revision from prepare_commit"`
	RequestID string `json:"request_id" jsonschema:"stable request ID for receipt recovery"`
	Message   string `json:"message" jsonschema:"UTF-8 log message up to 8192 bytes"`
}

type svnUpdateInput struct {
	repositoryInput
	Revision  string `json:"status_revision" jsonschema:"observed working-copy revision token from status"`
	RequestID string `json:"request_id" jsonschema:"stable request ID for receipt recovery"`
}

type svnAddInput struct {
	svnUpdateInput
	Path string `json:"path" jsonschema:"one unversioned path relative to the working-copy root"`
}

type svnSwitchInput struct {
	svnUpdateInput
	Scope string `json:"scope_id" jsonschema:"target location returned by scopes"`
}

func registerSVN(server *mcp.Server, p Projects, writes bool) {
	registerProjectTools(server, p, writes, "SVN")
	mcp.AddTool(server, &mcp.Tool{Name: SVNStatusTool, Description: "Read local SVN working-copy status and its observed revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
			status, err := p.Status(ctx, in.RepositoryID, "")
			if err == nil && status.SVN != nil && status.SVN.StatusRevision != "" {
				status.SVN.StatusRevision = p.svnToken() + status.SVN.StatusRevision
			}
			return nil, status, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "scopes", Description: "List current and conventional SVN repository locations for this project."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, sdk.SvnScopes, error) {
			var scopes sdk.SvnScopes
			err := p.call(ctx, in.RepositoryID, "scopes", sdk.RepositoryRequest{}, &scopes)
			return nil, scopes, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "history", Description: "Page through SVN history at one stable repository location."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnHistoryInput) (*mcp.CallToolResult, sdk.History, error) {
			page, err := p.svnHistory(ctx, in)
			return nil, page, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "commit_files", Description: "List the paths changed by this SVN revision in its selected scope."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnRevisionInput) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
			if in.Revision == "" {
				return nil, sdk.RepositoryStatus{}, ErrInvalidPath
			}
			var files sdk.RepositoryStatus
			err := p.call(ctx, in.RepositoryID, "status", sdk.RepositoryRequest{Revision: in.Revision,
				SVN: &sdk.SvnRequest{Scope: in.Scope}}, &files)
			return nil, files, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "diff", Description: "Compare SVN content and properties for a working-copy or historical path."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnDiffInput) (*mcp.CallToolResult, sdk.Difference, error) {
			var diff sdk.Difference
			err := p.call(ctx, in.RepositoryID, "diff", in.request(), &diff)
			return nil, diff, err
		})
	if p.comparisons != nil {
		mcp.AddTool(server, &mcp.Tool{Name: SVNCompareTool, Description: "Capture two SVN resource versions and prepare text and visual comparisons."},
			func(ctx context.Context, _ *mcp.CallToolRequest, in svnCompareInput) (*mcp.CallToolResult, sdk.ComparisonResult, error) {
				baseline := "worktree"
				if in.Revision != "" {
					baseline = "commit"
				}
				result, err := p.compareResource(ctx, diffInput{in.repositoryInput, in.Path, in.Revision, baseline}, in.Scope, in.Dark)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Captured SVN comparison"}}}, result, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: SVNReadComparisonTool, Description: "Read a bounded PNG chunk from an SVN comparison."},
			func(ctx context.Context, _ *mcp.CallToolRequest, in readComparisonInput) (*mcp.CallToolResult, comparisonChunkResult, error) {
				result, err := p.readComparison(ctx, in)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "SVN comparison PNG chunk"}}}, result, err
			})
	} else {
		server.RemoveTools(SVNCompareTool, SVNReadComparisonTool)
	}
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "prepare_commit", Description: "Review the exact working-copy paths, their effects, and the SVN destination."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnReviewInput) (*mcp.CallToolResult, sdk.CommitReview, error) {
			var review sdk.CommitReview
			err := p.call(ctx, in.RepositoryID, "prepare_commit", sdk.RepositoryRequest{
				SVN: &sdk.SvnRequest{Targets: in.Targets}}, &review)
			if err == nil && review.CanCommit {
				review.Revision = p.svnToken() + review.Revision
			}
			return nil, review, err
		})
	if writes {
		registerSVNWrites(server, p)
	}
}

func registerSVNWrites(server *mcp.Server, p Projects) {
	mcp.AddTool(server, &mcp.Tool{Name: SVNCommitTool, Description: "Commit only the reviewed SVN targets and return the server revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnCommitInput) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
			if !utf8.ValidString(in.Message) || strings.TrimSpace(in.Message) == "" ||
				strings.ContainsRune(in.Message, 0) || len(in.Message) > 8192 {
				return nil, sdk.CommitReceipt{}, ErrInvalidPath
			}
			receipt, err := p.svnWrite(ctx, "commit", in.RepositoryID, in.RequestID, in.Revision, in.Message,
				sdk.SvnRequest{Targets: in.Targets})
			return nil, receipt, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "add", Description: "Schedule one unversioned path. Directories use empty depth."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnAddInput) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
			receipt, err := p.svnWrite(ctx, "add", in.RepositoryID, in.RequestID, in.Revision, "",
				sdk.SvnRequest{Targets: []sdk.SvnTarget{{Path: in.Path}}})
			return nil, receipt, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "update", Description: "Update the SVN working copy and report any conflicts."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnUpdateInput) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
			receipt, err := p.svnWrite(ctx, "update", in.RepositoryID, in.RequestID, in.Revision, "", sdk.SvnRequest{})
			return nil, receipt, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: svnToolPrefix + "switch", Description: "Switch a clean working copy to a validated SVN repository location."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in svnSwitchInput) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
			receipt, err := p.svnWrite(ctx, "switch", in.RepositoryID, in.RequestID, in.Revision, "", sdk.SvnRequest{Scope: in.Scope})
			return nil, receipt, err
		})
}

func (p Projects) svnToken() string { return p.Session.Generation + ":" + p.Generation + ":" }

func (p Projects) svnHistory(ctx context.Context, in svnHistoryInput) (sdk.History, error) {
	var result sdk.History
	cursor := in.Cursor
	if cursor != "" {
		var ok bool
		cursor, ok = strings.CutPrefix(cursor, p.svnToken())
		if !ok {
			return result, ErrVersionConflict
		}
	}
	err := p.call(ctx, in.RepositoryID, "history", sdk.RepositoryRequest{Cursor: cursor, Limit: in.Limit,
		SVN: &sdk.SvnRequest{Scope: in.Scope}}, &result)
	if err == nil && result.Cursor != "" {
		result.Cursor = p.svnToken() + result.Cursor
	}
	return result, err
}

func (p Projects) svnWrite(ctx context.Context, action, id, requestID, token, message string, args sdk.SvnRequest) (sdk.CommitReceipt, error) {
	var receipt sdk.CommitReceipt
	if err := p.ready(ctx); err != nil {
		return receipt, err
	}
	revision, ok := strings.CutPrefix(token, p.svnToken())
	if !ok || revision == "" {
		return receipt, sdk.GitStaleOwner
	}
	if action == "commit" || action == "add" {
		targets, err := gitworker.NormalizeSVNTargets(args.Targets)
		if err != nil {
			return receipt, err
		}
		args.Targets = targets
	}
	done, err := p.Session.BeginWork()
	if err != nil {
		return receipt, err
	}
	defer done()
	record := library.CommandReceipt{RequestID: requestID, ToolID: svnToolPrefix + action, Target: id,
		ProviderGeneration: p.Generation}
	prior, admitted, err := p.Session.AdmitCommand(ctx, record, []any{token, message, args})
	if err != nil {
		return receipt, err
	}
	if !admitted {
		if prior.Result != nil {
			data, err := json.Marshal(prior.Result)
			if err != nil {
				return receipt, err
			}
			err = json.Unmarshal(data, &receipt)
			return receipt, err
		}
		if prior.State == "failed" {
			return receipt, sdk.GitError(prior.Problem)
		}
		return sdk.CommitReceipt{RequestID: requestID, Effects: prior.State}, nil
	}
	run, stop := context.WithTimeout(context.WithoutCancel(ctx), 78*time.Second)
	defer stop()
	err = p.write(run, id, action, sdk.RepositoryRequest{Revision: revision, Message: message, SVN: &args}, &receipt)
	receipt.RequestID = requestID
	receipt.Operation = action
	state, problem := "completed", ""
	if err != nil {
		problem = err.Error()
		preflight := []string{"invalid_request", "version_conflict", "permission_denied", "file_missing", "not_repository",
			"invalid_state", "stale_owner", "path_too_long", "svn_client_unavailable", "svn_out_of_date"}
		if slices.Contains(preflight, problem) || strings.HasPrefix(problem, "svn_parent_required: ") {
			state = "failed"
		} else {
			state, receipt.Effects = "unknown", "unknown"
		}
	} else if receipt.Effects == "unknown" {
		state, problem = "unknown", receipt.Diagnostic
	}
	write, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	var result any
	if state != "failed" {
		result = receipt
	}
	if saveErr := p.Session.CompleteCommand(write, requestID, state, problem, result); saveErr != nil {
		if receipt.Effects == "committed" || receipt.Effects == "completed" {
			receipt.Diagnostic = "receipt_save_failed"
			return receipt, nil
		}
		return sdk.CommitReceipt{RequestID: requestID, Effects: "unknown"}, nil
	}
	if state == "failed" {
		return receipt, sdk.GitError(problem)
	}
	return receipt, nil
}
