package automation

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMountToolPermissionAndHTTPCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session := &library.Session{Context: ctx, Workspace: library.Workspace{ID: "fixture"}}
	finished := make(chan struct{}, 1)
	path := t.TempDir()
	change := func(_ context.Context, request library.MountChange) (library.MountReceipt, func(), error) {
		if request.Path != path || request.RootID != "original" || !request.Select {
			t.Errorf("mount request decoded incorrectly: %+v", request)
		}
		return library.MountReceipt{RootID: request.RootID, Changed: true}, func() { finished <- struct{}{} }, nil
	}
	for _, test := range []struct {
		name    string
		writes  bool
		consent bool
	}{
		{name: "read-only", writes: false, consent: true},
		{name: "ordinary writes", writes: true, consent: false},
		{name: "manage-mounted-folders", writes: true, consent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var options Options
			if test.consent {
				options.ChangeMount = change
			}
			host, err := StartWith(session, nil, nil, test.writes, options)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "mount-contract", Version: "1"}, nil)
			connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint:   host.Grant.Endpoint,
				HTTPClient: &http.Client{Transport: authorizedTransport{token: host.Grant.Token}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			tools, err := connection.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			const mount = "gasset.framework.directory.mount"
			present := false
			for _, tool := range tools.Tools {
				present = present || tool.Name == mount
			}
			if present != (test.writes && test.consent) {
				t.Fatalf("mount tool discoverable = %v", present)
			}
			if !present {
				return
			}
			result, err := connection.CallTool(ctx, &mcp.CallToolParams{
				Name: mount, Arguments: mountRequest{Path: path, RootID: "original", Select: true},
			})
			if err != nil || result.IsError {
				t.Fatalf("mount failed: %v (%v)", result, err)
			}
			select {
			case <-finished:
			case <-ctx.Done():
				t.Fatal("mount response did not signal completion")
			}
		})
	}
}
