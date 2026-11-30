package automation

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCacheToolsPreserveScopeAndGrantBoundaries(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	cache := thumbnails.New(ctx, state, nil, nil, nil)
	t.Cleanup(cache.Close)
	session := &library.Session{Workspace: library.Workspace{ID: "sample"}, Context: ctx}
	createCache := func(id string) string {
		t.Helper()
		path := filepath.Join(state, "cache", "thumbnails", "workspaces", id)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(path, strings.Repeat("a", 64)+".png")
		if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	current, other := createCache("sample"), createCache("another")

	connect := func(writes, administration bool) (*mcp.ClientSession, map[string]bool) {
		t.Helper()
		server, err := StartWith(session, nil, nil, writes, Options{Thumbnails: cache, Administration: administration})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Close() })
		client := mcp.NewClient(&mcp.Implementation{Name: "cache-contract-test", Version: "1"}, nil)
		connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   server.Grant.Endpoint,
			HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		result, err := connection.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		published := make(map[string]bool)
		for _, tool := range result.Tools {
			published[tool.Name] = true
		}
		return connection, published
	}
	const prefix = "gasset.framework.cache."
	read, listed := connect(false, false)
	if !listed[prefix+"stats"] || !listed[prefix+"settings"] || listed[prefix+"clean"] ||
		listed[prefix+"rebuild"] || listed[prefix+"configure"] {
		t.Fatalf("incorrect read-only cache tool publication: %v", listed)
	}
	call := func(client *mcp.ClientSession, name string, arguments any) *mcp.CallToolResult {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: prefix + name, Arguments: arguments})
		if err != nil || result.IsError {
			t.Fatalf("cache %s: result=%+v error=%v", name, result, err)
		}
		return result
	}
	stats := call(read, "stats", struct{}{}).StructuredContent.(map[string]any)
	if stats["stored_bytes"] != "7" || stats["objects"] != "1" {
		t.Fatalf("incorrect scoped cache stats: %v", stats)
	}
	admin, listed := connect(true, true)
	if !listed[prefix+"clean"] || !listed[prefix+"rebuild"] || !listed[prefix+"configure"] {
		t.Fatalf("incorrect write/admin cache tool publication: %v", listed)
	}
	policy := call(admin, "configure", map[string]any{
		"quota_bytes": "1048576", "auto_cleanup": true, "interval_seconds": 30,
	}).StructuredContent.(map[string]any)
	if policy["quota_bytes"] != "1048576" || policy["auto_cleanup"] != true {
		t.Fatalf("incorrect persisted cache policy: %v", policy)
	}
	result := call(admin, "clean", struct{}{}).StructuredContent.(map[string]any)
	if result["removed_objects"] != "1" {
		t.Fatalf("incorrect cleanup receipt: %v", result)
	}
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		t.Fatalf("scoped cache entry survived: %v", err)
	}
	if body, err := os.ReadFile(other); err != nil || string(body) != "fixture" {
		t.Fatalf("other workspace cache changed: %v", err)
	}
	call(admin, "rebuild", map[string]any{"types": []string{"thumbnail"}})
}
