package remote

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRemoteWorkspaceScope(t *testing.T) {
	key := strings.Repeat("a", 32) + "." + strings.Repeat("b", 64)
	identity := Identity{ServerID: "server", AccountID: "reader", StartupID: "boot", GrantRevision: "7"}
	workspace := Workspace{ID: "project", Generation: "9", Name: "Project", Open: true}
	var stale, wrongIdentity atomic.Bool
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/mcp" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Tool string                     `json:"name"`
				Args map[string]any             `json:"arguments"`
				Meta map[string]json.RawMessage `json:"_meta"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		scope := map[string]string{}
		if err := json.Unmarshal(req.Params.Meta["gasset.framework/scope"], &scope); err != nil ||
			string(req.Params.Meta["io.modelcontextprotocol/protocolVersion"]) != `"`+protocol+`"` {
			t.Errorf("missing required scope and protocol metadata")
			return
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		defer func() { _ = json.NewEncoder(w).Encode(reply) }()
		if req.Method == "server/discover" && scope["kind"] == "application" {
			serverID := identity.ServerID
			if wrongIdentity.Load() {
				serverID = "new-server"
			}
			reply["result"] = map[string]any{"server_id": serverID, "account_id": identity.AccountID,
				"grant_revision": identity.GrantRevision, "supportedVersions": []string{protocol},
				"_meta": map[string]string{"gasset.framework/startup_id": identity.StartupID}}
			return
		}
		for name, value := range map[string]string{"server_id": identity.ServerID, "account_id": identity.AccountID,
			"startup_id": identity.StartupID, "grant_revision": identity.GrantRevision} {
			if string(req.Params.Meta["gasset.framework/"+name]) != fmt.Sprintf("%q", value) {
				t.Errorf("request missing pinned %s", name)
				return
			}
		}
		if req.Params.Tool == "gasset.framework.workspace.list" && scope["kind"] == "application" {
			reply["result"] = toolResult(map[string]any{"workspaces": []Workspace{workspace}})
			return
		}
		if req.Params.Tool == "gasset.framework.server.status" && scope["kind"] == "application" {
			if stale.Load() {
				reply["error"] = map[string]any{"code": -32602, "message": "permission_denied"}
				return
			}
			reply["result"] = toolResult(HostStatus{StateDirectory: "/srv/gasset/fixture", Socket: "/run/fixture.sock",
				StartupScan: true, OpenedWorkspaces: 1, BackgroundPlugins: []string{"git"}})
			return
		}
		if scope["kind"] != "workspace" || scope["workspace_id"] != workspace.ID || scope["generation"] != workspace.Generation {
			t.Errorf("unexpected workspace scope %v", scope)
			return
		}
		if stale.Load() {
			reply["error"] = map[string]any{"code": -32602, "message": "stale_session"}
			return
		}
		switch req.Params.Tool {
		case "gasset.framework.workspace.status":
			reply["result"] = toolResult(map[string]any{"directories": []Root{
				{ID: "mount", Name: "Assets", State: "online", AllowedPaths: []string{"Assets", "../outside"}},
				{ID: "offline", State: "offline", AllowedPaths: []string{""}},
			}})
		case "gasset.framework.resource.browse":
			if req.Params.Args["root_id"] != "mount" || req.Params.Args["path"] != "Assets" ||
				req.Params.Args["search"] != "obj" || req.Params.Args["offset"] != 40.0 ||
				req.Params.Args["limit"] != 40.0 || req.Params.Args["folders_first"] != true {
				t.Errorf("unexpected browse arguments %v", req.Params.Args)
				return
			}
			reply["result"] = toolResult(Page{Entries: []Entry{{Name: "object.png", Kind: "file", Path: "Assets/object.png", Bytes: 142}}, Complete: true})
		default:
			t.Errorf("unexpected tool %q", req.Params.Tool)
		}
	}))
	t.Cleanup(server.Close)
	trustTestServer(t, server)
	client, workspaces, err := Connect(t.Context(), server.URL+"/mcp", key, Identity{})
	if err != nil || len(workspaces) != 1 || workspaces[0] != workspace {
		t.Fatalf("discovery and workspaces: %v, %v", workspaces, err)
	}
	t.Cleanup(client.Close)
	if client.Identity() != identity {
		t.Fatal("unexpected remote identity")
	}
	host, err := client.HostStatus(t.Context())
	if err != nil || host.StateDirectory != "/srv/gasset/fixture" || !host.StartupScan || host.OpenedWorkspaces != 1 ||
		len(host.BackgroundPlugins) != 1 || host.BackgroundPlugins[0] != "git" {
		t.Fatalf("host status: %+v, %v", host, err)
	}
	roots, err := client.Roots(t.Context(), workspace)
	if err != nil || len(roots) != 1 || len(roots[0].AllowedPaths) != 1 || roots[0].AllowedPaths[0] != "Assets" {
		t.Fatalf("readable roots: %v, %v", roots, err)
	}
	count := requests.Load()
	for _, outside := range []string{"", "AssetsOther", "Assets/../Private", "/Assets"} {
		if _, err := client.Browse(t.Context(), workspace, roots[0], outside, "", 0); !errors.Is(err, ErrPermission) {
			t.Fatalf("browse %q: %v", outside, err)
		}
	}
	if requests.Load() != count {
		t.Fatal("sent an out-of-scope browse request")
	}
	page, err := client.Browse(t.Context(), workspace, roots[0], "Assets", "obj", PageSize)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Bytes != 142 {
		t.Fatalf("browse page: %v, %v", page, err)
	}
	stale.Store(true)
	if _, err := client.HostStatus(t.Context()); !errors.Is(err, ErrPermission) {
		t.Fatalf("host administration grant: %v", err)
	}
	if _, err := client.Roots(t.Context(), workspace); !errors.Is(err, ErrStale) {
		t.Fatalf("stale grant: %v", err)
	}
	wrongIdentity.Store(true)
	if _, _, err := Connect(t.Context(), server.URL+"/mcp", key, identity); !errors.Is(err, ErrPermission) {
		t.Fatalf("changed identity: %v", err)
	}
}

func TestRedirectDoesNotForwardMCPKey(t *testing.T) {
	var visited atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visited.Store(true) }))
	t.Cleanup(target.Close)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	trustTestServer(t, server)
	key := strings.Repeat("a", 32) + "." + strings.Repeat("b", 64)
	if _, _, err := Connect(t.Context(), server.URL, key, Identity{}); err == nil || visited.Load() {
		t.Fatal("client followed a remote redirect")
	}
}

func toolResult(value any) map[string]any {
	return map[string]any{"structuredContent": value}
}

func trustTestServer(t *testing.T, server *httptest.Server) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "fixture.pem")
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(file, certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", file)
}
