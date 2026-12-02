package automation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type authorizedTransport struct{ token string }

func TestNetworkHTTPRequiresExplicitPermission(t *testing.T) {
	server, err := startMCP(t.Context(), "", Options{Listen: "0.0.0.0:0"}, func(*Server) http.Handler {
		return http.NotFoundHandler()
	})
	if server != nil {
		_ = server.Close()
	}
	if err == nil {
		t.Fatal("a network HTTP listener started without explicit permission")
	}
}

func (transport authorizedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	outgoing := request.Clone(request.Context())
	outgoing.Header.Set("Authorization", "Bearer "+transport.token)
	return http.DefaultTransport.RoundTrip(outgoing)
}

func TestProviderAdministrationWireContracts(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	session := &library.Session{Workspace: library.Workspace{ID: "fixture", Name: "Fixture"}, Context: ctx}
	stopped := make(chan struct{}, 1)
	settings, err := library.OpenWorkspaces(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clipboardCalls := make(chan FileClipboardAction, 1)
	server, err := StartWith(session, nil, providers, true, Options{Settings: settings, Administration: true,
		OnStop: func() { stopped <- struct{}{} },
		FileClipboard: func(_ context.Context, generation string, action FileClipboardAction, _ library.Entry) error {
			if generation != providers.ExplorerGeneration() {
				return errors.New("wrong clipboard owner generation")
			}
			clipboardCalls <- action
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "contract-test", Version: "1"}, nil)
	connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.Grant.Endpoint, HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		result, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError {
			t.Fatalf("%s: %v, %v", name, result, err)
		}
		return result
	}
	result := call("provider_details", struct{}{})
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var details ProviderDetails
	if err := json.Unmarshal(data, &details); err != nil {
		t.Fatal(err)
	}
	if len(details.Providers) != 9 {
		t.Fatalf("provider details: %+v", details)
	}
	var explorer ProviderInfo
	for _, provider := range details.Providers {
		if provider.Manifest.ID == "image-thumbnails" {
			denied, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: "remove_provider",
				Arguments: ProviderRequest{ID: provider.Manifest.ID, Generation: provider.Generation}})
			if err != nil || !denied.IsError {
				t.Fatalf("built-in package was removable: %+v, %v", denied, err)
			}
		}
		if provider.Manifest.ID == plugins.ExplorerID {
			explorer = provider
		}
	}
	manifest := explorer.Manifest
	if !explorer.Enabled || !explorer.Bundled || manifest.Index != 100 || manifest.Scope != "Workspace" ||
		manifest.Stage != "Business" || !manifest.SharedWorkspaceRuntime || manifest.HeadlessSupport == nil || *manifest.HeadlessSupport ||
		manifest.SettingsSchemaID != "gasset.explorer.settings" || manifest.SettingsSchemaVersion != 2 ||
		len(manifest.Views) != 1 || manifest.Views[0].ID != plugins.ExplorerViewID {
		t.Fatalf("Resource explorer manifest: %+v", manifest)
	}
	sort := library.SortSpec{Field: library.SortModified, Descending: true, FoldersFirst: true}
	call("set_sort", sort)
	clipboard := call("file_clipboard", FileClipboardRequest{Action: ClipboardPaste})
	if clipboard.StructuredContent.(map[string]any)["state"] != "queued" || <-clipboardCalls != ClipboardPaste {
		t.Fatal("paste did not use the current Explorer clipboard handler")
	}
	badClipboard, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: "file_clipboard", Arguments: FileClipboardRequest{Action: ClipboardCopy}})
	if err != nil || !badClipboard.IsError {
		t.Fatalf("copy without a scoped asset revision was accepted: %+v, %v", badClipboard, err)
	}
	call("set_provider_enabled", ProviderToggle{ID: plugins.ExplorerID, Generation: explorer.Generation, Enabled: false})
	tools, err := connection.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "get_sort" || tool.Name == "set_sort" || tool.Name == "file_clipboard" {
			t.Fatalf("disabled Resource explorer still publishes %s", tool.Name)
		}
	}
	for _, disabled := range providers.Packages() {
		if disabled.ID == plugins.ExplorerID {
			call("set_provider_enabled", ProviderToggle{ID: plugins.ExplorerID, Generation: disabled.Generation, Enabled: true})
		}
	}
	call("get_sort", struct{}{})
	call("file_clipboard", FileClipboardRequest{Action: ClipboardPaste})
	if settings.Snapshot().Sort != sort {
		t.Fatal("provider lifecycle lost the saved sort")
	}
	call("stop_host", struct{}{})
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("stop request did not retain its HTTP response context")
	}
}

func TestWorkspaceGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	workspace := library.Workspace{ID: "fixture", Name: "Fixture", Roots: []library.Root{{ID: "root", Path: t.TempDir()}}}
	session := &library.Session{Workspace: workspace, Context: ctx}
	server, err := Start(session, library.NewFiles(t.TempDir()), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })

	for _, check := range []struct {
		token, origin string
		status        int
	}{
		{status: http.StatusUnauthorized},
		{token: server.Grant.Token, origin: "http://example.test", status: http.StatusNotFound},
	} {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.Grant.Endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		if check.token != "" {
			request.Header.Set("Authorization", "Bearer "+check.token)
		}
		if check.origin != "" {
			request.Header.Set("Origin", check.origin)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != check.status {
			t.Fatalf("grant check returned %d, expected %d", response.StatusCode, check.status)
		}
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "gasset-test", Version: "1"}, nil)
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
	for _, tool := range tools.Tools {
		if tool.Name == "file_action" || tool.Name == "file_undo" || tool.Name == "file_retry" || tool.Name == "file_recovery_latest" ||
			tool.Name == "file_recovery_history" || tool.Name == "file_operation_history" ||
			tool.Name == "gasset.framework.workspace.rename" {
			t.Fatalf("read-only grant exposes %s", tool.Name)
		}
	}
	response, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: "workspace", Arguments: struct{}{}})
	if err != nil || response.IsError {
		t.Fatalf("workspace tool returned %v, %v", response, err)
	}
	body, err := json.Marshal(response.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var actual library.Workspace
	if err := json.Unmarshal(body, &actual); err != nil {
		t.Fatal(err)
	}
	if actual.ID != workspace.ID || len(actual.Roots) != 1 || actual.Roots[0] != workspace.Roots[0] {
		t.Fatalf("workspace response returned %+v", actual)
	}
}

func TestWorkspaceRenamePreservesGrantAndRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	state := t.TempDir()
	store, err := library.OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := store.Add("Fixture", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session := &library.Session{Workspace: workspace, Context: ctx}
	server, err := StartWith(session, nil, nil, true, Options{Settings: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "workspace-test", Version: "1"}, nil)
	connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   server.Grant.Endpoint,
		HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	for _, check := range []struct {
		name string
		args any
	}{
		{"gasset.framework.workspace.rename", map[string]string{"name": " Renamed "}},
		{"workspace", struct{}{}},
	} {
		response, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: check.name, Arguments: check.args})
		if err != nil || response.IsError {
			t.Fatalf("%s returned %v, %v", check.name, response, err)
		}
		body, err := json.Marshal(response.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var renamed library.Workspace
		if err := json.Unmarshal(body, &renamed); err != nil {
			t.Fatal(err)
		}
		if renamed.Name != "Renamed" || renamed.ID != workspace.ID || len(renamed.Roots) != 1 || renamed.Roots[0] != workspace.Roots[0] {
			t.Fatalf("%s returned %+v", check.name, renamed)
		}
	}
	reopened, err := library.OpenWorkspaces(state)
	if err != nil {
		t.Fatal(err)
	}
	if saved, ok := reopened.Lookup(workspace.ID); !ok || saved.Name != "Renamed" || reopened.Snapshot().Active != workspace.ID {
		t.Fatalf("workspace registration after rename: %+v", reopened.Snapshot())
	}
}
