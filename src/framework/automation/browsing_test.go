package automation

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHiddenBrowseHTTPRetainsLocalAndRemoteScopes(t *testing.T) {
	ctx := t.Context()
	root := library.Root{ID: "root", Path: t.TempDir()}
	for name, body := range map[string]string{".gitignore": "ignored.txt\n", "ignored.txt": "ignored", ".dotfile": "dotfile", "visible.txt": "visible"} {
		if err := os.WriteFile(filepath.Join(root.Path, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := library.OpenCatalog(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if err := catalog.Scan(ctx, root, ".", nil); err != nil {
		t.Fatal(err)
	}
	session := &library.Session{Context: ctx, Workspace: library.Workspace{ID: "fixture", Roots: []library.Root{root}}, Catalog: catalog}
	for _, remote := range []bool{false, true} {
		name := "local"
		var options Options
		if remote {
			name = "remote"
			options.Remote = &RemoteHost{ServerID: "fixture-server", StateDirectory: t.TempDir()}
		}
		t.Run(name, func(t *testing.T) {
			server, err := StartWith(session, nil, nil, false, options)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "browse-contract-test", Version: "1"}, nil)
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
			if published["browse_files"] == remote {
				t.Fatalf("incorrect local browse tool registration: %v", published["browse_files"])
			}
			call := func(name string, arguments any, rejected bool) map[string]any {
				t.Helper()
				result, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
				if err != nil || result.IsError != rejected {
					t.Fatalf("%s: got %+v (%v), rejection expected=%v", name, result, err, rejected)
				}
				if rejected {
					return nil
				}
				return result.StructuredContent.(map[string]any)
			}
			if remote {
				call("resolve_folder", FolderPathRequest{Root: root.ID, Path: ".", Hidden: true}, true)
				call("suggest_folders", FolderPathRequest{Root: root.ID, Path: ".", Hidden: true}, true)
				return
			}
			body := call("browse_files", BrowseRequest{Root: root.ID}, false)
			regular := body["entries"].([]any)
			if len(regular) != 1 || regular[0].(map[string]any)["name"] != "visible.txt" {
				t.Fatalf("standard browse: %+v", regular)
			}
			regularTotals := body["totals"].(map[string]any)
			if regularTotals["files"] != float64(3) || body["matched"] != float64(1) {
				t.Fatalf("regular browse totals: %+v", body)
			}
			body = call("browse_files", BrowseRequest{Root: root.ID, Hidden: true, Search: "ignored"}, false)
			rows := body["entries"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["ignored"] != true {
				t.Fatalf("hidden browse lost its ignore marker: %+v", rows)
			}
			exact := call("browse_files", BrowseRequest{Root: root.ID, Hidden: true, Extensions: []string{".txt"}}, false)
			if len(exact["entries"].([]any)) != 2 || exact["matched"] != float64(2) {
				t.Fatalf("local exact suffix match: %+v", exact)
			}
			call("browse_files", BrowseRequest{Root: root.ID, Extensions: []string{"txt"}}, true)
			if body["totals"].(map[string]any)["bytes"] != regularTotals["bytes"] || body["matched"] != float64(1) {
				t.Fatalf("search or visibility changed independent totals: %+v", body)
			}
			call("browse_files", BrowseRequest{Root: "ungranted", Hidden: true}, true)
		})
	}
}
