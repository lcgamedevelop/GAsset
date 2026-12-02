package headless

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func TestHeadlessFileExtensionQueries(t *testing.T) {
	client, stop := startTestMCPWithOptions(t, t.Context(), Options{
		StateDir: t.TempDir(), Listen: "0.0.0.0:0", AllowHTTP: true, Administration: true, Writes: true,
	}, remote.Connect)
	defer stop()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if unauthorized, _, err := remote.Connect(ctx, client.Address(), strings.Repeat("x", 32), remote.Identity{}); err == nil {
		unauthorized.Close()
		t.Fatal("remote HTTP accepted an invalid MCP Key")
	}
	mount := t.TempDir()
	for _, name := range []string{"lower.png", "upper.PNG", "README", ".hidden.private-test", "kept.unknown-test", " nonportable.unshared-test"} {
		if err := os.WriteFile(filepath.Join(mount, name), []byte("fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	workspace := addTestWorkspace(t, ctx, client, "Extensions", mount)
	if toolAvailable(t, ctx, client, workspace, "gasset.framework.transfer.download_begin") {
		t.Fatal("cleartext network MCP advertises the legacy content transfer tools")
	}
	roots, err := client.Roots(ctx, workspace)
	if err != nil || len(roots) != 1 {
		t.Fatalf("workspace mounts: %+v (%v)", roots, err)
	}
	const tool = "gasset.framework.resource.file_extensions"
	if !toolAvailable(t, ctx, client, workspace, tool) || toolAvailable(t, ctx, client, remote.Workspace{}, tool) {
		t.Fatal("file extension discovery should belong to the workspace scope")
	}
	// Wait for the fixture's initial catalog publication before querying one revision.
	for {
		page, err := client.Browse(ctx, workspace, roots[0], "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if page.Complete {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	var options plugins.FileExtensionOptions
	callTestTool(t, ctx, client, workspace, tool, map[string]string{"root_id": roots[0].ID, "path": ""}, &options)
	if !options.Complete || options.TypesRevision == "" || options.CatalogRevision == 0 || options.Limited ||
		!slices.Contains(options.Unregistered, "") || !slices.Contains(options.Unregistered, ".unknown-test") ||
		slices.Contains(options.Unregistered, ".private-test") || slices.Contains(options.Unregistered, ".unshared-test") {
		t.Fatalf("scoped options: %+v", options)
	}
	var image []string
	for _, group := range options.Groups {
		if group.PluginID == "image-thumbnails" {
			for _, kind := range group.Types {
				if kind.TypeID == "image" {
					image = kind.Extensions
				}
			}
		}
	}
	for _, extension := range []string{".PNG", ".png", ".jpeg"} {
		if !slices.Contains(image, extension) {
			t.Fatalf("missing registered or observed image extension %s: %v", extension, image)
		}
	}
	if err := client.CallTool(ctx, tool, workspace, map[string]string{"root_id": "ungranted", "path": ""}, &options); !errors.Is(err, remote.ErrPermission) {
		t.Fatalf("extension discovery outside the grant: %v", err)
	}
	var page remote.Page
	callTestTool(t, ctx, client, workspace, "gasset.framework.resource.browse", map[string]any{
		"root_id": roots[0].ID, "path": "", "limit": 25, "extensions": []string{".PNG", ""},
	}, &page)
	if len(page.Entries) != 2 || page.Entries[0].Name != "README" || page.Entries[1].Name != "upper.PNG" {
		t.Fatalf("remote suffix match: %+v", page.Entries)
	}
	sorted, err := client.BrowseSorted(ctx, workspace, roots[0], "", "", 0, library.SortSpec{
		Field: library.SortName, Descending: true,
	})
	if err != nil || !sorted.Sortable || !sorted.NewFolder || len(sorted.Entries) == 0 || sorted.Entries[0].Name != "upper.PNG" {
		t.Fatalf("remote descending sort: %+v (%v)", sorted, err)
	}
	var assets automation.ListResult
	callTestTool(t, ctx, client, workspace, "list_assets", automation.ListRequest{Root: roots[0].ID, Extensions: []string{".png"}}, &assets)
	if len(assets.Entries) != 1 || assets.Entries[0].Name != "lower.png" {
		t.Fatalf("indexed suffix match: %+v", assets.Entries)
	}
	if err := client.CallTool(ctx, "list_assets", workspace, automation.ListRequest{Extensions: []string{"." + strings.Repeat("x", 32)}}, &assets); err == nil {
		t.Fatal("an overlong extension was accepted")
	}
	request := automation.ActionRequest{Action: library.NewFolder, DestinationRoot: roots[0].ID, Name: "New Folder"}
	var receipt library.Receipt
	callTestTool(t, ctx, client, workspace, "file_action", request, &receipt)
	if info, err := os.Stat(filepath.Join(mount, request.Name)); err != nil || !info.IsDir() || receipt.OperationID == "" {
		t.Fatalf("remote create: %+v (%v)", receipt, err)
	}
	if err := client.CallTool(ctx, "file_action", workspace, request, &receipt); !errors.Is(err, remote.ErrTransferConflict) {
		t.Fatalf("duplicate remote folder: %v", err)
	}
	request.Name = ".gasset-protected"
	if err := client.CallTool(ctx, "file_action", workspace, request, &receipt); !errors.Is(err, remote.ErrPermission) {
		t.Fatalf("remote create in protected path: %v", err)
	}
	original := sorted.Entries[0]
	if original.AssetID <= 0 || original.Revision == "" {
		t.Fatal("writable browse did not return a revision-checked file handle")
	}
	rename := automation.ActionRequest{Action: library.Rename, SourceID: original.AssetID, SourceRevision: "stale", Name: "renamed.PNG"}
	if err := client.CallTool(ctx, "file_action", workspace, rename, &receipt); !errors.Is(err, remote.ErrStale) {
		t.Fatalf("remote rename with stale revision: %v", err)
	}
	rename.SourceRevision = original.Revision
	callTestTool(t, ctx, client, workspace, "file_action", rename, &receipt)
	if _, err := os.Stat(filepath.Join(mount, rename.Name)); err != nil {
		t.Fatalf("remote rename: %v", err)
	}
	callTestTool(t, ctx, client, workspace, "file_undo", automation.UndoFileRequest{Token: receipt.UndoToken}, &receipt)
	if _, err := os.Stat(filepath.Join(mount, original.Name)); err != nil {
		t.Fatalf("remote undo rename: %v", err)
	}
}
