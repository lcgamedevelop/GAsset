package artboard

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const editableBoard = "preview 1\n" +
	"# Keep this comment and the quoted values.\n" +
	"screen first \"Original\" size=1920x1080 at=0,0\n" +
	"  image img rect=0,0,100,100 src=\"pictures/missing photo.png\" root=\"asset\" slice=4,5,6,7 sliceScale=0.5 tint=#DD9977\n" +
	"screen second \"Second\" size=640x480 at=1940,0\n"

func TestArtboardEditTools(t *testing.T) {
	root := library.Root{ID: "drawing", Path: t.TempDir()}
	assetRoot := library.Root{ID: "asset", Path: t.TempDir()}
	path := filepath.Join(root.Path, "screen.uipreview")
	if err := os.WriteFile(path, []byte(editableBoard), 0o640); err != nil {
		t.Fatal(err)
	}
	oldSource := filepath.Join(t.TempDir(), "original")
	if err := os.Link(path, oldSource); err != nil {
		t.Fatal(err)
	}
	workspace := library.Workspace{ID: rand.Text(), Roots: []library.Root{root, assetRoot}}
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := library.OpenSession(ctx, t.TempDir(), workspace, providers.Classify, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var entry library.Entry
	for entry.ID == 0 {
		entries, err := session.Catalog.List(ctx, library.Query{RootID: root.ID, Directory: "."})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) > 0 {
			entry = entries[0]
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("canvas was not indexed")
		case <-time.After(10 * time.Millisecond):
		}
	}
	state := t.TempDir()
	files := library.NewFiles(state)
	connect := func(writes bool) (*automation.Server, *mcp.ClientSession) {
		t.Helper()
		server, err := automation.StartWith(session, files, providers, writes, automation.Options{WorkspaceTools: RegisterTools})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Close() })
		client := mcp.NewClient(&mcp.Implementation{Name: "artboard-test", Version: "1"}, nil)
		connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.Grant.Endpoint,
			HTTPClient: &http.Client{Transport: authorizedTransport{token: server.Grant.Token}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		return server, connection
	}
	_, readOnly := connect(false)
	server, writer := connect(true)
	for _, tool := range listTools(t, ctx, readOnly) {
		if tool.Name == toolPrefix+"replace" {
			t.Fatal("read-only grant exposed a replacement tool")
		}
	}
	inventory, err := readOnly.CallTool(ctx, &mcp.CallToolParams{Name: toolPrefix + "list",
		Arguments: CanvasListInput{RootID: root.ID, Query: "SCREE"}})
	if err != nil || inventory.IsError {
		t.Fatalf("read-only canvas list: %+v, %v", inventory, err)
	}
	got, err := json.Marshal(inventory.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var page CanvasPage
	if err := json.Unmarshal(got, &page); err != nil || len(page.Items) != 1 ||
		page.Items[0] != (CanvasItem{ResourceID: strconv.FormatInt(entry.ID, 10), RootID: root.ID, Path: "screen.uipreview"}) ||
		page.Cursor != "" {
		t.Fatalf("unexpected read-only canvas list: %+v, %v", page, err)
	}
	layout, err := readOnly.CallTool(ctx, &mcp.CallToolParams{Name: toolPrefix + "export_layout",
		Arguments: readInput{ResourceID: strconv.FormatInt(entry.ID, 10)}})
	if err != nil || layout.IsError {
		t.Fatalf("read-only layout export: %+v, %v", layout, err)
	}
	rawLayout, err := json.Marshal(layout.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var exported LayoutExport
	if err := json.Unmarshal(rawLayout, &exported); err != nil {
		t.Fatal(err)
	}
	if exported.Version != 1 || exported.FileRevision == "" || exported.RootID != root.ID ||
		len(exported.Canvas.Screens) != 2 || len(exported.Canvas.Screens[0].Layers) != 1 {
		t.Fatalf("unexpected layout exported: %+v", exported)
	}
	image := exported.Canvas.Screens[0].Layers[0]
	if image.Asset != (Asset{Root: "asset", Path: "pictures/missing photo.png"}) || image.Tint != "#DD9977" ||
		image.Fit != "stretch" || image.Slice == nil ||
		*image.Slice != (NineSlice{Left: 4, Top: 5, Right: 6, Bottom: 7, Scale: .5}) {
		t.Fatalf("layout lost the original asset or slice styles: %+v", image)
	}
	call := func(tool string, input any, result any, failure bool) {
		t.Helper()
		reply, err := writer.CallTool(ctx, &mcp.CallToolParams{Name: toolPrefix + tool, Arguments: input})
		if err != nil || reply.IsError != failure {
			t.Fatalf("%s: %+v, %v", tool, reply, err)
		}
		if result != nil {
			data, err := json.Marshal(reply.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, result); err != nil {
				t.Fatal(err)
			}
		}
	}
	var current EditSource
	call("read", readInput{ResourceID: strconv.FormatInt(entry.ID, 10)}, &current, false)
	if !current.Valid || current.Contents != editableBoard || len(current.Screens) != 2 || current.Screens[0].Width != 1920 {
		t.Fatalf("unexpected source: %+v", current)
	}
	var validation Validation
	call("validate", validateInput{RootID: root.ID, Text: strings.Replace(editableBoard, `root="asset"`, `root="outside"`, 1)}, &validation, false)
	if validation.Valid || len(validation.Diagnostics) != 1 || validation.Diagnostics[0].Line != 4 {
		t.Fatalf("invalid asset scope: %+v", validation)
	}
	update := replaceInput{ResourceID: current.ResourceID, FileRevision: current.FileRevision,
		Text: strings.Replace(editableBoard, "Original", "Reworked", 1), RequestKey: "edit-1"}
	invalid := update
	invalid.Text = "preview 3\n"
	call("replace", invalid, nil, true)
	assertBody(t, path, editableBoard)
	var replaced, replay ReplaceResult
	call("replace", update, &replaced, false)
	call("replace", update, &replay, false)
	if replay != replaced || replaced.FileRevision == update.FileRevision ||
		replaced.OperationID == "" || replaced.OperationID != replaced.UndoToken {
		t.Fatalf("replacement or replay revision was wrong: %+v, %+v", replaced, replay)
	}
	assertBody(t, path, update.Text)
	stale := update
	stale.RequestKey = "edit-2"
	call("replace", stale, nil, true)
	assertBody(t, path, update.Text)

	// Recreate the on-disk state immediately after a witnessed source was
	// retired. Both text assets retain the exact recorded identities.
	stage := interruptRetiredEdit(t, state, workspace.ID, path, oldSource, replaced.OperationID)
	other := filepath.Join(root.Path, "other.uipreview")
	if err := os.WriteFile(other, []byte(editableBoard), 0o640); err != nil {
		t.Fatal(err)
	}
	session.Refresh()
	var replacement library.Entry
	for replacement.ID == 0 {
		entries, err := session.Catalog.List(ctx, library.Query{RootID: root.ID, Directory: "."})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 1 && entries[0].Name == "other.uipreview" {
			replacement = entries[0]
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("interruption fixture index: %+v", entries)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := session.Catalog.Find(ctx, entry.ID); err == nil {
		t.Fatal("interrupted source remained indexed")
	}
	files = library.NewFiles(state)
	server, writer = connect(true)
	wrongResource := update
	wrongResource.ResourceID = strconv.FormatInt(replacement.ID, 10)
	call("replace", wrongResource, nil, true)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a different indexed resource published the interrupted edit: %v", err)
	}
	call("replace", update, &replay, false)
	if replay != replaced {
		t.Fatalf("replayed source lost the original resource ID or receipt: %+v", replay)
	}
	assertBody(t, path, update.Text)
	assertBody(t, other, editableBoard)
	if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovered edit left the private stage: %v", err)
	}

	if err := providers.SetEnabled("artboards", false); err != nil {
		t.Fatal(err)
	}
	server.RefreshWorkspaceTools()
	for _, tool := range listTools(t, ctx, writer) {
		if strings.HasPrefix(tool.Name, toolPrefix) {
			t.Fatalf("disabled provider still exposes %s", tool.Name)
		}
	}
}

func interruptRetiredEdit(t *testing.T, state, workspace, output, original string, id library.UndoToken) string {
	t.Helper()
	recordPath := filepath.Join(state, "recovery-objects", workspace, string(id)+".json")
	data, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	var edit map[string]json.RawMessage
	if err := json.Unmarshal(record["source_edit"], &edit); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := json.Unmarshal(edit["stage"], &name); err != nil || !strings.HasPrefix(name, ".gasset-replace-") {
		t.Fatalf("missing private replacement stage: %v", err)
	}
	stage := filepath.Join(filepath.Dir(output), name)
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(stage)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := library.FileIdentity(directory)
	if err := errors.Join(err, directory.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(output, filepath.Join(stage, "replacement")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(original, filepath.Join(stage, "original")); err != nil {
		t.Fatal(err)
	}
	edit["stage_identity"], _ = json.Marshal(identity)
	record["published"] = json.RawMessage("false")
	record["source_edit"], err = json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return stage
}

type authorizedTransport struct{ token string }

func (transport authorizedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	outgoing := request.Clone(request.Context())
	outgoing.Header.Set("Authorization", "Bearer "+transport.token)
	return http.DefaultTransport.RoundTrip(outgoing)
}

func listTools(t *testing.T, ctx context.Context, connection *mcp.ClientSession) []*mcp.Tool {
	t.Helper()
	result, err := connection.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result.Tools
}

func assertBody(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("source was altered: %q, %v", data, err)
	}
}
