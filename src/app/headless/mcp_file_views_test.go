package headless

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/app/mcpcli"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func TestHeadlessFilesViewsAndReviewedPaste(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	state, mount := t.TempDir(), t.TempDir()
	write := func(relative, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(mount, relative), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(relative, expected string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(mount, relative))
		if err != nil || string(data) != expected {
			t.Fatalf("%s: %q (%v)", relative, data, err)
		}
	}
	for _, directory := range []string{"incoming", "target", "empty"} {
		if err := os.Mkdir(filepath.Join(mount, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("incoming/same.txt", "incoming file")
	write("incoming/move.txt", "moving file")
	write("incoming/ignore.bin", "filtered")
	write("target/same.txt", "original")
	client, stop := startTestMCP(t, ctx, state)
	defer func() { stop() }()
	workspace := addTestWorkspace(t, ctx, client, "Files", mount)
	other := addTestWorkspace(t, ctx, client, "Other", t.TempDir())
	roots, err := client.Roots(ctx, workspace)
	if err != nil || len(roots) != 1 {
		t.Fatalf("workspace roots: %+v %v", roots, err)
	}
	incoming := library.FileViewLocation{RootID: roots[0].ID, Directory: "incoming"}
	target := library.FileViewLocation{RootID: roots[0].ID, Directory: "target"}
	empty := library.FileViewLocation{RootID: roots[0].ID, Directory: "empty"}
	const prefix = "gasset.framework.view."
	call := func(tool string, input, output any) {
		t.Helper()
		callTestTool(t, ctx, client, workspace, prefix+tool, input, output)
	}
	var a, b library.LogicalView
	call("open", struct{}{}, &a)
	call("open", struct{}{}, &b)
	if toolAvailable(t, ctx, client, remote.Workspace{}, prefix+"files.update") {
		t.Fatal("host scope advertised a workspace view command")
	}
	initialRevision := a.Revision
	change := func(request automation.FileViewUpdate) {
		t.Helper()
		request.ID, request.Revision = a.ID, a.Revision
		a = library.LogicalView{}
		call("files.update", request, &a)
	}
	change(automation.FileViewUpdate{Location: &incoming, Filters: &library.FileViewFilters{Extensions: []string{".txt"}}})
	var page automation.FileViewPage
	for len(page.Entries) < 2 {
		call("files.browse", automation.FileViewBrowse{ID: a.ID}, &page)
		if len(page.Entries) >= 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if len(page.Entries) != 2 || page.Entries[0].Name != "move.txt" || page.Entries[1].Name != "same.txt" || page.Revision != a.Revision {
		t.Fatalf("view filters or ordering: %+v", page)
	}
	moving := library.FileViewAssetRef{ID: page.Entries[0].ID, Revision: page.Entries[0].Revision}
	same := library.FileViewAssetRef{ID: page.Entries[1].ID, Revision: page.Entries[1].Revision}
	change(automation.FileViewUpdate{Selection: &same, Preview: &same})
	if a.Files.Selection.ID != same.ID || a.Files.Preview.ID != same.ID || a.Files.Preview.Path != "incoming/same.txt" {
		t.Fatalf("view selection and preview: %+v", a.Files)
	}
	var untouched library.LogicalView
	call("state", map[string]string{"view_session_id": b.ID}, &untouched)
	if untouched.Files != nil {
		t.Fatalf("view state leaked: %+v", untouched)
	}
	if err := client.CallTool(ctx, prefix+"files.browse", other, automation.FileViewBrowse{ID: a.ID}, &page); !errors.Is(err, remote.ErrStale) {
		t.Fatalf("view crossed workspace grants: %v", err)
	}
	if err := client.CallTool(ctx, prefix+"files.update", workspace,
		automation.FileViewUpdate{ID: a.ID, Revision: initialRevision, Location: &target}, &untouched); err == nil || err.Error() != "stale_view" {
		t.Fatalf("accepted stale view mutation: %v", err)
	}
	if err := client.CallTool(ctx, prefix+"files.update", workspace,
		automation.FileViewUpdate{ID: a.ID, Revision: a.Revision, Location: &library.FileViewLocation{RootID: roots[0].ID, Directory: "../"}},
		&untouched); !errors.Is(err, remote.ErrPermission) {
		t.Fatalf("navigation escaped the mounted root: %v", err)
	}
	var clipboard automation.ViewClipboardResult
	call("files.clipboard", automation.ViewClipboardRequest{ID: a.ID, Revision: a.Revision, Action: "copy"}, &clipboard)
	a.Revision = clipboard.Revision
	if clipboard.Action != "copy" || clipboard.Source.ID != same.ID {
		t.Fatalf("clipboard staging from selection: %+v", clipboard)
	}
	var otherClipboard automation.ViewClipboardResult
	call("files.clipboard", automation.ViewClipboardRequest{ID: b.ID, Action: "read"}, &otherClipboard)
	if otherClipboard.Source != nil {
		t.Fatalf("clipboard crossed view sessions: %+v", otherClipboard)
	}
	change(automation.FileViewUpdate{Location: &target})
	change(automation.FileViewUpdate{History: "back"})
	if *a.Files.Location != incoming || a.Files.Selection != nil || a.Files.Preview != nil {
		t.Fatalf("back did not restore only the location: %+v", a.Files)
	}
	change(automation.FileViewUpdate{History: "forward"})
	if *a.Files.Location != target {
		t.Fatalf("forward did not restore the destination: %+v", a.Files)
	}
	change(automation.FileViewUpdate{Reveal: &same, Filters: &library.FileViewFilters{Extensions: []string{".bin"}}})
	if *a.Files.Location != incoming || a.Files.Selection == nil || a.Files.Selection.ID != same.ID ||
		len(a.Files.Filters.Extensions) != 0 {
		t.Fatalf("reveal did not show the asset in its parent folder: %+v", a.Files)
	}
	change(automation.FileViewUpdate{Location: &target})
	refresh := func() {
		t.Helper()
		id := a.ID
		a = library.LogicalView{}
		call("state", map[string]string{"view_session_id": id}, &a)
	}
	prepare := func(destination *library.FileViewLocation, source *library.FileViewAssetRef, action library.Action) automation.PastePreviewResult {
		t.Helper()
		refresh()
		var preview automation.PastePreviewResult
		call("files.paste_preview", automation.PastePreviewRequest{
			ID: a.ID, Revision: a.Revision, Destination: destination, Source: source, Action: action,
		}, &preview)
		if preview.Revision != a.Revision+1 || preview.ID == "" {
			t.Fatalf("paste preview: %+v", preview)
		}
		return preview
	}
	confirm := func(preview automation.PastePreviewResult, requestID, decision string) automation.PasteResult {
		t.Helper()
		var result automation.PasteResult
		call("files.paste_confirm", automation.PasteConfirmRequest{ID: a.ID, Preview: preview.ID, RequestID: requestID, Decision: decision}, &result)
		return result
	}
	conflict := prepare(nil, nil, "")
	if conflict.Destination != target || !conflict.Conflict || !slices.Equal(conflict.Decisions, []string{"keep_both", "skip"}) {
		t.Fatalf("conflict choices: %+v", conflict)
	}
	if err := client.CallTool(ctx, prefix+"files.paste_confirm", workspace,
		automation.PasteConfirmRequest{ID: b.ID, Preview: conflict.ID, RequestID: "foreign-review", Decision: "keep_both"},
		&automation.PasteResult{}); err == nil || err.Error() != "stale_preview" {
		t.Fatalf("a different view confirmed the paste: %v", err)
	}
	if result := confirm(conflict, "skipped-copy", "skip"); result.State != "skipped" || result.Receipt != nil {
		t.Fatalf("skip result: %+v", result)
	}
	files, err := os.ReadDir(filepath.Join(mount, "target"))
	if err != nil || len(files) != 1 {
		t.Fatalf("preview or skip had file effects: %v %v", files, err)
	}
	conflict = prepare(nil, nil, "")
	write("target/same.txt", "changed after preview")
	if result := confirm(conflict, "stale-copy", "keep_both"); result.State != "stale" || result.Receipt != nil {
		t.Fatalf("stale destination was accepted: %+v", result)
	}
	conflict = prepare(nil, nil, "")
	result := confirm(conflict, "copied-with-conflict", "keep_both")
	if result.State != "committed" || result.Receipt == nil || result.Receipt.UndoToken == "" || result.Receipt.Path == "target/same.txt" {
		t.Fatalf("keep both result: %+v", result)
	}
	read("target/same.txt", "changed after preview")
	read(filepath.FromSlash(result.Receipt.Path), "incoming file")
	if got := confirm(conflict, "copied-with-conflict", "keep_both"); got.Receipt == nil || *got.Receipt != *result.Receipt {
		t.Fatalf("retry changed the receipt: %+v", got)
	}
	if err := client.CallTool(ctx, prefix+"files.paste_confirm", workspace,
		automation.PasteConfirmRequest{ID: a.ID, Preview: conflict.ID, RequestID: "copied-with-conflict", Decision: "skip"},
		&automation.PasteResult{}); err == nil || err.Error() != "request_conflict" {
		t.Fatalf("the same request ID accepted a different decision: %v", err)
	}
	move := prepare(&empty, &moving, library.Move)
	var canceled map[string]bool
	call("files.paste_cancel", map[string]string{"view_session_id": a.ID, "preview_id": move.ID}, &canceled)
	if !canceled["canceled"] {
		t.Fatal("paste was not canceled")
	}
	move = prepare(&empty, &moving, library.Move)
	moved := confirm(move, "moved-indexed-drop", "apply")
	if moved.Receipt == nil || moved.State != "committed" || moved.Receipt.Path != "empty/move.txt" {
		t.Fatalf("indexed drop move: %+v", moved)
	}
	read("empty/move.txt", "moving file")
	if _, err := os.Stat(filepath.Join(mount, "incoming/move.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("move left its original in place: %v", err)
	}
	var reversed library.Receipt
	callTestTool(t, ctx, client, workspace, "file_undo", automation.UndoFileRequest{Token: moved.Receipt.UndoToken}, &reversed)
	read("incoming/move.txt", "moving file")

	runner := &mcpcli.Runner{Resolve: func(context.Context) (mcpcli.Target, error) {
		return mcpcli.Target{Client: client, Workspace: workspace}, nil
	}}
	var output bytes.Buffer
	if err := runner.Execute(ctx, `call gasset.framework.view.files.update {"location":{"root_id":"`+roots[0].ID+`","directory":"incoming"}}`, &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runner.Execute(ctx, `call gasset.framework.view.files.browse`, &output); err != nil || !bytes.Contains(output.Bytes(), []byte("same.txt")) {
		t.Fatalf("the MCP command runner lost its workspace view: %s %v", &output, err)
	}
	runner.Close()

	cancelOnRetirement := prepare(&empty, nil, "")
	var details automation.ProviderDetails
	callTestTool(t, ctx, client, remote.Workspace{}, "provider_details", struct{}{}, &details)
	for _, provider := range details.Providers {
		if provider.Manifest.ID == plugins.ExplorerID {
			callTestTool(t, ctx, client, remote.Workspace{}, "set_provider_enabled",
				automation.ProviderToggle{ID: plugins.ExplorerID, Generation: provider.Generation, Enabled: false}, &map[string]bool{})
			break
		}
	}
	if toolAvailable(t, ctx, client, workspace, prefix+"files.paste_confirm") {
		t.Fatal("retired provider still exposed paste confirmation")
	}
	callTestTool(t, ctx, client, remote.Workspace{}, "provider_details", struct{}{}, &details)
	for _, provider := range details.Providers {
		if provider.Manifest.ID == plugins.ExplorerID {
			callTestTool(t, ctx, client, remote.Workspace{}, "set_provider_enabled",
				automation.ProviderToggle{ID: plugins.ExplorerID, Generation: provider.Generation, Enabled: true}, &map[string]bool{})
			break
		}
	}
	if err := client.CallTool(ctx, prefix+"files.paste_confirm", workspace,
		automation.PasteConfirmRequest{ID: a.ID, Preview: cancelOnRetirement.ID, RequestID: "retired-preview", Decision: "apply"},
		&automation.PasteResult{}); err == nil || err.Error() != "stale_preview" {
		t.Fatalf("a preview survived provider retirement: %v", err)
	}
	stop()
	client, stop = startTestMCPWithOptions(t, ctx, Options{StateDir: state}, remote.ConnectLocal)
	workspace, err = client.OpenWorkspace(ctx, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if toolAvailable(t, ctx, client, workspace, prefix+"files.paste_confirm") ||
		!toolAvailable(t, ctx, client, workspace, prefix+"files.browse") {
		t.Fatal("read-only grants advertised the wrong Files tools")
	}
	var journal library.CommandReceipt
	callTestTool(t, ctx, client, workspace, "gasset.framework.operation.get",
		map[string]string{"request_id": "copied-with-conflict"}, &journal)
	if journal.State != "completed" || journal.Result["state"] != "committed" {
		t.Fatalf("paste receipt did not survive host restart: %+v", journal)
	}
}
