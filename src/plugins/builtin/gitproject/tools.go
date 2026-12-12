package gitproject

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const toolPrefix = "gasset.git."
const DiscoverRepositoriesTool = toolPrefix + "discover_repositories"
const RegisterRepositoriesTool = toolPrefix + "register_repositories"

// Leave room in the 256 KiB request for the MCP wrapper and owner metadata.
const registrationBatchBytes = 192 << 10
const ErrSelectionTooLarge = sdk.GitError("selection_too_large")

const BranchesTool = toolPrefix + sdk.GitBranchesAction

var tools = []string{
	BranchesTool,
	toolPrefix + "inspect_directory", toolPrefix + "list_repositories", toolPrefix + "locate_repository",
	toolPrefix + "register_repository", toolPrefix + "unregister_repository", toolPrefix + "select_repository",
	DiscoverRepositoriesTool, RegisterRepositoriesTool,
	toolPrefix + "status", toolPrefix + "history", toolPrefix + "commit_files", toolPrefix + "diff",
	toolPrefix + "stage", toolPrefix + "unstage", toolPrefix + "prepare_commit", toolPrefix + "commit",
	CompareTool, ReadComparisonTool,
}

type registrationReview struct {
	directoryInput
	Identity            string `json:"identity" jsonschema:"worktree identity returned by inspection or discovery"`
	Generation          string `json:"provider_generation" jsonschema:"provider generation returned by inspection or discovery"`
	WorkspaceGeneration string `json:"workspace_generation" jsonschema:"workspace generation returned by inspection or discovery"`
}

func (r registrationReview) candidate() Candidate {
	return Candidate{RootID: r.RootID, RelativePath: r.RelativePath, Identity: r.Identity,
		Generation: r.Generation, WorkspaceGeneration: r.WorkspaceGeneration}
}

func (c Candidate) review() registrationReview {
	return registrationReview{directoryInput{c.RootID, c.RelativePath}, c.Identity, c.Generation, c.WorkspaceGeneration}
}

type registerInput struct {
	directoryInput
	Expected registrationReview `json:"expected" jsonschema:"confirmed root, relative directory and identity from inspection"`
}

type discoverInput struct {
	After *DiscoveryCursor `json:"after,omitempty" jsonschema:"continuation returned by the previous discovery page"`
}

type registerBatchInput struct {
	Expected []registrationReview `json:"expected" jsonschema:"selected worktrees reviewed in discovery"`
}

func (in registerBatchInput) validateSize() error {
	data, err := json.Marshal(in)
	if err == nil && len(data) > registrationBatchBytes {
		return ErrSelectionTooLarge
	}
	return err
}

type repositoryInput struct {
	RepositoryID string `json:"repo_id" jsonschema:"registered Git repository ID in this workspace"`
}

type historyInput struct {
	Ref string `json:"ref,omitempty" jsonschema:"HEAD, all, or an exact ref from gasset.git.branches"`
	repositoryInput
	Cursor string `json:"cursor,omitempty" jsonschema:"continuation from the previous history response"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"page size from 1 to 100, defaults to 40"`
}

type branchesInput struct {
	repositoryInput
	Cursor string `json:"cursor,omitempty" jsonschema:"continuation from the previous branch page"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"page size from 1 to 100, defaults to 40"`
}

type commitInput struct {
	repositoryInput
	OID string `json:"oid" jsonschema:"selected commit object ID"`
}

type diffInput struct {
	repositoryInput
	Path     string `json:"path" jsonschema:"selected repository-relative file path"`
	OID      string `json:"oid,omitempty" jsonschema:"compare this commit against its first parent"`
	Baseline string `json:"baseline" jsonschema:"worktree, staged, or commit"`
}

func (in diffInput) valid() bool {
	return (in.Baseline == "commit") == (in.OID != "") &&
		(in.Baseline == "staged" || in.Baseline == "worktree" || in.Baseline == "commit")
}

type stageInput struct {
	repositoryInput
	Path string `json:"path" jsonschema:"exact file path relative to the registered repository"`
}

type commitMessageInput struct {
	repositoryInput
	Revision  string `json:"revision" jsonschema:"current staged revision from prepare_commit"`
	Message   string `json:"message" jsonschema:"confirmed local commit message up to 8192 bytes"`
	RequestID string `json:"request_id" jsonschema:"stable request ID for retry and durable receipt lookup"`
}

type viewInput struct {
	ViewID string `json:"view_session_id,omitempty"`
}

type repositoryViewInput struct {
	repositoryInput
	ViewID string `json:"view_session_id"`
}

// RegisterTools adds workspace-scoped Git operations while the provider is enabled.
func RegisterTools(server *mcp.Server, session *library.Session, files *library.Files, providers *plugins.Host, writes bool, comparing comparison.Service) func() {
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok && (strings.HasPrefix(call.Params.Name, toolPrefix) || strings.HasPrefix(call.Params.Name, svnToolPrefix)) {
				generation, _ := call.Params.GetMeta()[sdk.ProviderGenerationMeta].(string)
				if generation != "" {
					ctx = context.WithValue(ctx, expectedGenerationKey{}, generation)
				}
			}
			return next(ctx, method, req)
		}
	})
	var lock sync.Mutex
	var generation string
	refresh := func() {
		lock.Lock()
		defer lock.Unlock()
		provider, enabled := providers.Binding(sdk.BindingVersionControl)
		if !enabled || !slices.ContainsFunc(provider.Views, func(view sdk.UIContribution) bool {
			return view.Kind == "repository"
		}) {
			if generation != "" {
				server.RemoveTools(tools...)
				server.RemoveTools(svnTools...)
				generation = ""
			}
			return
		}
		if generation != provider.Generation {
			generation = provider.Generation
			projects := Projects{Session: session, Providers: providers, Generation: generation, Files: files}
			register(server, projects, writes)
			if slices.Contains(provider.Actions, sdk.GitBranchesAction) {
				mcp.AddTool(server, &mcp.Tool{Name: BranchesTool, Description: "Read local and remote-tracking branch references and the worktree HEAD state."},
					func(ctx context.Context, _ *mcp.CallToolRequest, in branchesInput) (*mcp.CallToolResult, sdk.GitBranches, error) {
						value, err := projects.Branches(ctx, in.RepositoryID, in.Cursor, in.Limit)
						return nil, value, err
					})
			} else {
				server.RemoveTools(BranchesTool)
			}
			if comparing.Renderer != nil && sdk.SupportsGitComparison(provider.Actions) {
				projects.comparisons = &gitComparisons{service: comparing, slots: make(chan struct{}, 2)}
				registerComparisonTools(server, projects)
			} else {
				server.RemoveTools(CompareTool, ReadComparisonTool)
			}
			if sdk.SupportsSVN(provider.Actions) {
				svn := projects
				svn.backend = SVN
				if svn.comparisons == nil && comparing.Renderer != nil {
					svn.comparisons = &gitComparisons{service: comparing, slots: make(chan struct{}, 2)}
				}
				registerSVN(server, svn, writes)
			} else {
				server.RemoveTools(svnTools...)
			}
		}
	}
	refresh()
	return refresh
}

func register(server *mcp.Server, p Projects, writes bool) {
	registerProjectTools(server, p, writes, "Git")
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "status", Description: "Read the branch and staged and unstaged changes of a registered worktree."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
			value, err := p.Status(ctx, in.RepositoryID, "")
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "history", Description: "Read a page of commits from a registered worktree. Choose a branch with ref on a host that exposes gasset.git.branches. Restart on version_conflict."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in historyInput) (*mcp.CallToolResult, sdk.History, error) {
			value, err := p.History(ctx, in.RepositoryID, in.Cursor, in.Limit, in.Ref)
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "commit_files", Description: "Read changed Git paths against a commit's first parent, including rename sources."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in commitInput) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
			if in.OID == "" {
				return nil, sdk.RepositoryStatus{}, ErrInvalidPath
			}
			value, err := p.Status(ctx, in.RepositoryID, in.OID)
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "diff", Description: "Read a staged, worktree, or committed file difference."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in diffInput) (*mcp.CallToolResult, sdk.Difference, error) {
			if !in.valid() {
				return nil, sdk.Difference{}, ErrInvalidPath
			}
			value, err := p.Diff(ctx, in.RepositoryID, in.OID, in.Path, in.Baseline == "staged")
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "prepare_commit", Description: "Read staged files and the revision required for local commit confirmation."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, sdk.CommitReview, error) {
			value, err := p.PrepareCommit(ctx, in.RepositoryID)
			return nil, value, err
		})
	if !writes {
		return
	}
	for _, action := range []string{"stage", "unstage"} {
		mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + action, Description: "Change whether the selected local file is staged and report any separate status read failure."},
			func(ctx context.Context, _ *mcp.CallToolRequest, in stageInput) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
				value, err := p.SetStaged(ctx, in.RepositoryID, in.Path, action == "stage")
				return nil, value, err
			})
	}
	mcp.AddTool(server, &mcp.Tool{Name: toolPrefix + "commit", Description: "Create a local commit of the exact reviewed staged revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in commitMessageInput) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
			value, err := p.CommitCommand(ctx, in.RequestID, in.RepositoryID, in.Revision, in.Message)
			return nil, value, err
		})
}

func registerProjectTools(server *mcp.Server, p Projects, writes bool, label string) {
	prefix := p.backend.prefix()
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "discover_repositories", Description: "Scan mounted workspace directories for " + label + " projects. Follow next to continue."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in discoverInput) (*mcp.CallToolResult, DiscoveryPage, error) {
			page, err := p.Discover(ctx, in.After)
			return nil, page, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "inspect_directory", Description: "Identify the " + label + " working copy containing a mounted folder."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in directoryInput) (*mcp.CallToolResult, Candidate, error) {
			if in.RootID == "" {
				return nil, Candidate{}, ErrInvalidPath
			}
			value, err := p.Inspect(ctx, in.RootID, in.RelativePath)
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "list_repositories", Description: "List registered " + label + " projects and their availability."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in viewInput) (*mcp.CallToolResult, List, error) {
			value, err := p.List(ctx)
			if err == nil && in.ViewID != "" {
				view, viewErr := library.ViewSessionsFrom(ctx).Read(in.ViewID)
				if viewErr != nil {
					return nil, List{}, viewErr
				}
				if slices.ContainsFunc(value.Repositories, func(repository Registered) bool { return repository.ID == view.RepositoryID }) {
					value.Selected = view.RepositoryID
				}
			}
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "locate_repository", Description: "Resolve a registered worktree to a path on this host."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, Registered, error) {
			value, err := p.Locate(ctx, in.RepositoryID)
			return nil, value, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "select_repository", Description: "Select a repository in this logical view session."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryViewInput) (*mcp.CallToolResult, library.LogicalView, error) {
			if _, err := p.Locate(ctx, in.RepositoryID); err != nil {
				return nil, library.LogicalView{}, err
			}
			view, err := library.ViewSessionsFrom(ctx).SelectRepository(in.ViewID, in.RepositoryID, p.owner())
			return nil, view, err
		})
	if !writes {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "register_repository", Description: "Save an inspected repository in this workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in registerInput) (*mcp.CallToolResult, Registered, error) {
			if in.RootID == "" {
				return nil, Registered{}, ErrInvalidPath
			}
			value, err := p.Register(ctx, in.RootID, in.RelativePath, in.Expected.candidate())
			if err != nil {
				return nil, Registered{}, err
			}
			located, err := p.resolve(ctx, value)
			return nil, located, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "register_repositories", Description: "Validate and add the selected " + label + " projects in one workspace registration update."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in registerBatchInput) (*mcp.CallToolResult, RegistrationBatch, error) {
			if err := in.validateSize(); err != nil {
				return nil, RegistrationBatch{}, err
			}
			candidates := make([]Candidate, len(in.Expected))
			for i, expected := range in.Expected {
				candidates[i] = expected.candidate()
			}
			result, err := p.RegisterMany(ctx, candidates)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "unregister_repository", Description: "Remove a registration from this workspace while preserving the repository."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repositoryInput) (*mcp.CallToolResult, map[string]any, error) {
			value, err := p.Remove(ctx, in.RepositoryID)
			return nil, map[string]any{"repo_id": in.RepositoryID, "removed": value}, err
		})
}
