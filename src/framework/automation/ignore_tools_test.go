package automation

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestIgnoreToolsKeepGlobalAndWorkspaceGrantsSeparate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	state := t.TempDir()
	store, err := library.OpenGlobalIgnoreStore(state)
	if err != nil {
		t.Fatal(err)
	}
	session, err := library.OpenSessionWithIgnores(ctx, state, library.Workspace{
		ID: "fixture", Roots: []library.Root{{ID: "root", Path: t.TempDir()}},
	}, nil, nil, store.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	const prefix = "gasset.framework.resource."
	for _, grants := range []struct {
		name          string
		admin, writes bool
	}{
		{name: "read-only"},
		{name: "workspace-only", writes: true},
		{name: "administration", admin: true, writes: true},
	} {
		t.Run(grants.name, func(t *testing.T) {
			server, err := StartWith(session, nil, nil, grants.writes, Options{
				Administration: grants.admin, IgnoreSettings: store, SetGlobalIgnores: store.Replace,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "ignore-rules-contract", Version: "1"}, nil)
			connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint:   server.Grant.Endpoint,
				HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			tools, err := connection.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			published := make(map[string]bool)
			for _, tool := range tools.Tools {
				published[tool.Name] = true
			}
			if !published[prefix+"policy"] || !published[prefix+"path_ignored"] ||
				published[prefix+"set_policy"] != grants.writes ||
				published[prefix+"global_ignore_rules"] != grants.admin ||
				published[prefix+"set_global_ignore_rules"] != (grants.admin && grants.writes) {
				t.Fatalf("incorrect ignore tool publication: %v", published)
			}
			call := func(name string, args any, wantError bool) map[string]any {
				t.Helper()
				result, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: prefix + name, Arguments: args})
				if err != nil || result.IsError != wantError {
					t.Fatalf("%s: expected tool error %v, got %+v (%v)", name, wantError, result, err)
				}
				if wantError {
					return nil
				}
				return result.StructuredContent.(map[string]any)
			}
			if grants.admin {
				globals := call("global_ignore_rules", struct{}{}, false)
				if globals["revision"] != "0" || globals["use_gitignore"] != true {
					t.Fatalf("unexpected initial policy: %+v", globals)
				}
				globals = call("set_global_ignore_rules", map[string]any{
					"revision": "1", "patterns": []string{"*.global"}, "use_gitignore": false,
				}, false)
				if globals["revision"] != "1" || globals["use_gitignore"] != false {
					t.Fatalf("global change did not take effect: %+v", globals)
				}
			}
			if !grants.writes || grants.admin {
				return
			}
			request := map[string]any{
				"revision": "1",
				"rules": []map[string]any{
					{"path": "private", "extension": ".PNG"},
					{"root_id": "root", "path": "private/allowed.png", "recursive": false, "enabled": true},
				},
				"ignored_paths": []map[string]any{
					{"root_id": "root", "path": "fixtures/literal[.txt", "directory": "fixtures"},
				},
				"ignored_patterns": []map[string]any{
					{"root_id": "root", "directory": "fixtures", "pattern": "*.tmp"},
				},
			}
			policy := call("set_policy", request, false)
			if policy["revision"] != "1" {
				t.Fatalf("workspace change did not take effect: %+v", policy)
			}
			first := policy["rules"].([]any)[0].(map[string]any)
			if first["recursive"] != true || first["enabled"] != false {
				t.Fatalf("omitted processing rule defaults changed: %+v", first)
			}
			for pathName, wantAllowed := range map[string]bool{"private/deep/denied.png": false, "private/allowed.png": true} {
				_, err := session.CheckProcessing(ctx, library.Entry{RootID: "root", Relative: pathName})
				if (err == nil) != wantAllowed {
					t.Fatalf("processing %s: expected allowed=%v, got %v", pathName, wantAllowed, err)
				}
			}
			call("set_policy", request, true)
			for _, path := range []string{"fixtures/literal[.txt", "fixtures/a.tmp"} {
				if probe := call("path_ignored", map[string]any{"root_id": "root", "path": path, "directory": false}, false); probe["ignored"] != true {
					t.Fatalf("%s not ignored: %+v", path, probe)
				}
			}
			call("path_ignored", map[string]any{"root_id": "other", "path": "fixtures/a.tmp", "directory": false}, true)
		})
	}
}
