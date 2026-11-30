package automation

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestIconManagementRequiresAdministrationAndPublishes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	icons := preferences.OpenIcons(dir)
	image := filepath.Join(dir, "fixture.svg")
	if err := os.WriteFile(image, []byte(`<svg viewBox="0 0 8 8"><rect x="1" y="1" width="6" height="6"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	session := &library.Session{Context: ctx, Workspace: library.Workspace{ID: "fixture"}}
	updated := make(chan struct{}, 2)
	for _, admin := range []bool{false, true} {
		server, err := StartWith(session, nil, nil, true, Options{
			Icons: icons, Administration: admin, IconsChanged: func() { updated <- struct{}{} },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		client := mcp.NewClient(&mcp.Implementation{Name: "icon-test", Version: "1"}, nil)
		conn, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.Grant.Endpoint,
			HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		list, err := conn.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		tools := make(map[string]bool)
		for _, tool := range list.Tools {
			tools[tool.Name] = true
		}
		if !tools["gasset.framework.application.icons"] ||
			tools["gasset.framework.application.validate_icon"] != admin ||
			tools["gasset.framework.application.set_icon"] != admin {
			t.Fatalf("icon permission differs for administration=%v: %v", admin, tools)
		}
		if !admin {
			continue
		}
		call := func(name string, args map[string]string) {
			t.Helper()
			result, err := conn.CallTool(ctx, &mcp.CallToolParams{Name: "gasset.framework.application." + name, Arguments: args})
			if err != nil || result.IsError {
				t.Fatalf("%s: %+v, %v", name, result, err)
			}
		}
		call("validate_icon", map[string]string{"path": image})
		call("set_icon", map[string]string{"id": "folder", "path": image})
		if _, found := icons.Lookup("folder"); !found {
			t.Fatal("shared icon store was not updated")
		}
		call("set_icon", map[string]string{"id": ""})
		if _, found := icons.Lookup("folder"); found {
			t.Fatal("shared icon remained after reset")
		}
		if len(updated) != 2 {
			t.Fatal("missing window invalidation callback")
		}
	}
}
