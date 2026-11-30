package automation

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type globalIgnoreRequest struct {
	Revision     string   `json:"revision" jsonschema:"next version of the global ignore rules"`
	Patterns     []string `json:"patterns" jsonschema:"ordered application-wide ignore patterns"`
	UseGitIgnore *bool    `json:"use_gitignore,omitempty" jsonschema:"apply mount-local .gitignore files"`
}

type ignoreProbe struct {
	Root      string `json:"root_id" jsonschema:"the mounted root identifier"`
	Path      string `json:"path" jsonschema:"workspace-relative path"`
	Directory bool   `json:"directory" jsonschema:"whether the path refers to a directory"`
}

type processingRuleRequest struct {
	RootID    string `json:"root_id,omitempty" jsonschema:"mount ID, or omit for any mount"`
	Path      string `json:"path,omitempty" jsonschema:"root-relative path, or omit for any path"`
	Extension string `json:"extension,omitempty" jsonschema:"case-insensitive extension including its dot"`
	Recursive *bool  `json:"recursive,omitempty" jsonschema:"include descendants of the path, defaults to true"`
	Enabled   bool   `json:"enabled,omitempty" jsonschema:"allow thumbnail processing, defaults to false"`
}

type workspaceIgnoreRequest struct {
	Revision string                  `json:"revision"`
	Patterns []library.IgnorePattern `json:"ignored_patterns"`
	Paths    []library.IgnorePath    `json:"ignored_paths"`
	Rules    []processingRuleRequest `json:"rules"`
}

func registerIgnoreTools(server *mcp.Server, session *library.Session, options Options, writes bool) {
	if options.IgnoreSettings != nil && options.Administration {
		mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.resource.global_ignore_rules", Description: "Read application-wide ignore rules and platform defaults."},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, library.GlobalIgnores, error) {
				return nil, options.IgnoreSettings.Snapshot(), nil
			})
		if writes && options.SetGlobalIgnores != nil {
			mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.resource.set_global_ignore_rules", Description: "Save global ignore rules and rescan open workspaces."},
				func(ctx context.Context, _ *mcp.CallToolRequest, request globalIgnoreRequest) (*mcp.CallToolResult, library.GlobalIgnores, error) {
					value := options.IgnoreSettings.Snapshot()
					value.Revision, value.Patterns = request.Revision, request.Patterns
					if request.UseGitIgnore != nil {
						value.UseGitIgnore = *request.UseGitIgnore
					}
					if err := options.SetGlobalIgnores(ctx, value); err != nil {
						return nil, library.GlobalIgnores{}, err
					}
					options.notifySettingsChange()
					return nil, options.IgnoreSettings.Snapshot(), nil
				})
		}
	}
	if session.Catalog == nil {
		return
	}
	policy := func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, library.WorkspaceIgnores, error) {
		value, err := session.WorkspaceIgnores(ctx)
		if value.Rules == nil {
			value.Rules = []library.ProcessingRule{}
		}
		return nil, value, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.resource.policy", Description: "Read ordered resource processing rules, exact ignored paths, and ignore patterns for this workspace."}, policy)
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.resource.path_ignored", Description: "Check ignore rules for a path in the granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request ignoreProbe) (*mcp.CallToolResult, map[string]bool, error) {
			ignored, err := session.IsIgnored(ctx, request.Root, request.Path, request.Directory)
			return nil, map[string]bool{"ignored": ignored}, err
		})
	if writes {
		mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.resource.set_policy", Description: "Save processing rules, mounted-root ignore paths and ordered patterns, then rescan the workspace."},
			func(ctx context.Context, req *mcp.CallToolRequest, request workspaceIgnoreRequest) (*mcp.CallToolResult, library.WorkspaceIgnores, error) {
				next := library.WorkspaceIgnores{Revision: request.Revision, Paths: request.Paths, Patterns: request.Patterns}
				if request.Rules != nil {
					next.Rules = make([]library.ProcessingRule, len(request.Rules))
					for i, rule := range request.Rules {
						next.Rules[i] = library.ProcessingRule{RootID: rule.RootID, Path: rule.Path,
							Extension: rule.Extension, Recursive: rule.Recursive == nil || *rule.Recursive, Enabled: rule.Enabled}
					}
				}
				if err := session.ReplaceWorkspaceIgnores(ctx, next); err != nil {
					return nil, library.WorkspaceIgnores{}, err
				}
				if options.WorkspacePolicyChanged != nil {
					options.WorkspacePolicyChanged(session)
				}
				return policy(ctx, req, struct{}{})
			})
	}
}
