package automation

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPasteReceiptRecoversAfterPublicationBeforeReply(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"source", "target", "blocked"} {
		if err := os.Mkdir(filepath.Join(mount, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const name = "example.txt"
	if err := os.WriteFile(filepath.Join(mount, "source", name), []byte("durable"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspace := library.Workspace{ID: "paste-test", Name: "Files", Roots: []library.Root{{ID: "assets", Path: mount}}}
	openSession := func() *library.Session {
		t.Helper()
		session, err := library.OpenSession(ctx, state, workspace, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	session := openSession()
	source, err := session.CaptureMountedSelection(ctx, "assets", "source/"+name)
	if err != nil {
		t.Fatal(err)
	}
	review := func(directory string, action library.Action) library.PasteReview {
		t.Helper()
		destination, err := session.CaptureTransferTarget(ctx, "assets", directory)
		if err != nil {
			t.Fatal(err)
		}
		result, err := library.ReviewPaste(ctx, source, destination, action)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	files := library.NewFiles(state)
	retired := errors.New("the fixture's provider retired")
	checks := 0
	_, err = files.PasteReviewed(ctx, review("blocked", library.Move), false, "guarded-test", func() error {
		checks++
		if checks == 3 {
			return retired
		}
		return nil
	})
	if !errors.Is(err, retired) {
		t.Fatalf("the last publication check did not stop the move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mount, "blocked", name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the rejected move published a destination: %v", err)
	}
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	writer := library.WithCommandCaller(ctx, host.MCPAccountIDForToken(token), "retired-host-startup")
	const requestID = "lost-after-publication"
	request := PasteConfirmRequest{ID: "original-view", Preview: "original-preview", RequestID: requestID, Decision: "apply"}
	_, admitted, err := session.AdmitCommand(writer, library.CommandReceipt{
		RequestID: requestID, ToolID: pasteConfirmTool, Target: "assets", ProviderGeneration: "original-provider",
	}, request)
	if err != nil || !admitted {
		t.Fatalf("paste was not admitted: %v", err)
	}
	key, err := library.CommandPublicationKey(writer, requestID)
	if err != nil {
		t.Fatal(err)
	}
	published, err := files.PasteReviewed(writer, review("target", library.Copy), false, key, func() error { return nil })
	if err != nil || published.UndoToken == "" {
		t.Fatalf("paste was not published: %+v, %v", published, err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	session = openSession()
	server, err := StartWith(session, library.NewFiles(state), nil, false, Options{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "paste recovery fixture", Version: "1"}, nil)
	connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: server.Grant.Endpoint, HTTPClient: &http.Client{Transport: authorizedTransport{token: token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	reply, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: "gasset.framework.operation.get",
		Arguments: map[string]string{"request_id": requestID}})
	if err != nil || reply.IsError {
		t.Fatalf("could not look up the lost reply: %+v, %v", reply, err)
	}
	wire, err := json.Marshal(reply.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var outcome library.CommandReceipt
	if err := json.Unmarshal(wire, &outcome); err != nil {
		t.Fatal(err)
	}
	got, err := priorPaste(outcome)
	if err != nil || got.State != "committed" || got.RootID != "assets" || got.Receipt == nil ||
		got.Receipt.Path != "target/"+name || got.Receipt.UndoToken != published.UndoToken {
		t.Fatalf("reopened outcome: %+v, %v", got, err)
	}
}
