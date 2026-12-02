package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
)

func TestDesktopLoopbackAccountSurvivesRestart(t *testing.T) {
	state := t.TempDir()
	connect := func() remote.Identity {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		runtime, err := host.Open(ctx, state, "unused", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer runtime.Close()
		server, err := startDesktopMCP(runtime, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		client, _, err := remote.ConnectLocal(ctx, server.Grant.Endpoint, server.Grant.Token, remote.Identity{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		return client.Identity()
	}
	first, second := connect(), connect()
	if first.ServerID != second.ServerID || first.AccountID != second.AccountID || first.StartupID == second.StartupID {
		t.Fatal("desktop MCP restart changed the stable identity or reused the startup identity")
	}
}

func TestRemoteGitWithLocalTerminal(t *testing.T) {
	workspace := remote.Workspace{ID: "assets", Name: "Assets", Generation: "1", Open: true}
	profile := remote.Profile{ID: "site", Name: "Studio"}
	key := remoteViewKey(profile, workspace)
	conn := &remote.Client{}
	view := remoteBrowser{profile: profile, workspace: workspace, feature: "git",
		git: remoteGitCapability{generation: "git-v1"}}
	d := &Desktop{
		localMCP: &automation.Server{},
		remote: remoteState{active: key, views: map[string]remoteBrowser{key: view},
			connections: map[string]remoteConnection{profile.ID: {client: conn}}},
	}
	d.git.scope = d.remoteGitScope(view)
	d.git.show, d.git.statusReady, d.git.split = true, true, 400
	d.git.repository = gitproject.Registered{ID: "repo", Name: "Studio Repo", Available: true}
	d.git.nextRefresh = time.NewTimer(time.Hour)
	t.Cleanup(d.stopGitWork)
	d.terminal.visible = true
	for _, locale := range []string{"en", "zh-Hans"} {
		d.remote.views[key] = view
		tester := ui.NewTester(d.view, 980, 650)
		tester.SetLocale(locale)
		commit, exists := tester.Access(surfaceLabel(locale, "gasset.git.commit_review"))
		if exists {
			t.Fatalf("%s remote read-only writable action: %+v", locale, commit)
		}
		add, exists := tester.Access(surfaceLabel(locale, "gasset.app.terminal.new"))
		if !exists || add.Offscreen || add.Disabled {
			t.Fatalf("%s remote shell dock action: %+v", locale, add)
		}
		if tester.HasText("MCP") {
			t.Fatalf("%s remote terminal exposes the retired MCP action", locale)
		}
	}
	tester := ui.NewTester(d.view, 980, 650)
	tester.SetLocale("en")
	if err := tester.Click("Files"); err != nil {
		t.Fatal(err)
	}
	if d.remote.active != key || d.git.show || !tester.HasText("Studio / Assets") {
		t.Fatal("returning from Git used a different workspace")
	}
	view = d.remote.views[key]
	view.git = remoteGitCapability{}
	d.remote.views[key] = view
	tester.Frame()
	if _, found := tester.Access("Version Control"); found {
		t.Fatal("the sidebar kept a withdrawn Git contribution")
	}
}

func TestDefaultGitPackageOffersUninstall(t *testing.T) {
	host, err := plugins.OpenHost(t.Context(), t.TempDir(), "unused")
	if err != nil {
		t.Fatal(err)
	}
	d := &Desktop{providers: host, pluginUI: pluginState{packages: host.Packages()}}
	tester := ui.NewTester(d.pluginList, 980, 620)
	tester.SetLocale("en")
	if err := tester.Click("Uninstall"); err != nil {
		t.Fatal(err)
	}
	if d.pluginUI.removeID != "git" || !tester.HasText("Uninstall Version Control from This device?") {
		t.Fatalf("uninstall targeted %q", d.pluginUI.removeID)
	}
	if err := tester.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if _, found := host.Find("git"); !found {
		t.Fatal("cancel removed Git")
	}
}

func TestRemoteFilesFolderCreationFollowsWorkspaceCapability(t *testing.T) {
	profile := remote.Profile{ID: "server", Name: "Resource Server"}
	workspace := remote.Workspace{ID: "assets", Name: "Assets", Generation: "1", Open: true}
	root := remote.Root{ID: "root", Name: "Mounted Assets", AllowedPaths: []string{""}}
	view := remoteBrowser{profile: profile, workspace: workspace, root: root, directory: "Scenes",
		page: remote.Page{Complete: true, Sortable: true}}
	key := remoteViewKey(profile, workspace)
	d := &Desktop{remote: remoteState{active: key, views: map[string]remoteBrowser{key: view}}}
	tester := ui.NewTester(d.remoteFiles, 1000, 650)
	tester.SetLocale("en")
	if _, found := tester.Access("New folder"); found {
		t.Fatal("a read-only remote workspace offered folder creation")
	}
	view.page.NewFolder = true
	d.remote.views[key] = view
	tester.Frame()
	if err := tester.Click("New folder"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("Resource Server / Assets / Mounted Assets/Scenes") {
		t.Fatal("the folder dialog did not show the remote destination")
	}
	if err := tester.Click("Cancel"); err != nil || d.remote.newFolder {
		t.Fatalf("cancel did not close the folder dialog: %v", err)
	}
}

func TestRemoteUploadBatchReviewPreservesTargetAndSkipsIdentical(t *testing.T) {
	profile := remote.Profile{ID: "server", Name: "Resource Server"}
	workspace := remote.Workspace{ID: "assets", Name: "Assets", Generation: "1", Open: true}
	view := remoteBrowser{profile: profile, workspace: workspace, root: remote.Root{ID: "root", Name: "Mounted Assets"}, directory: "Changed View"}
	key := remoteViewKey(profile, workspace)
	batch := &remoteUploadBatch{view: view, directory: "Original Target", confirm: true,
		items: []remoteUploadItem{{name: "same.bin", status: "identical"}}}
	d := &Desktop{remote: remoteState{active: key, uploads: map[string]*remoteUploadBatch{key: batch}}}
	tester := ui.NewTester(d.remoteUploadBatchFeedback, 1000, 650)
	tester.SetLocale("en")
	if !tester.HasText("Resource Server / Assets / Mounted Assets/Original Target") || !tester.HasText("Identical") {
		t.Fatal("comparison lost its fixed destination or item result")
	}
	confirm, ok := tester.Access(surfaceLabel("en", "gasset.app.remote.transfer.confirm"))
	if !ok || !confirm.Disabled {
		t.Fatalf("identical items were offered for upload: %+v", confirm)
	}
}

func TestRemoteSmallFileBatchesSpanSubdirectories(t *testing.T) {
	items := make([]remoteUploadItem, library.TransferSmallBatchMax+1)
	for index := range items {
		directory := fmt.Sprintf("branch-%d", index%4)
		items[index] = remoteUploadItem{status: "new", directory: directory, name: fmt.Sprintf("%s/%d.bin", directory, index)}
	}
	items[0].status = "updated"
	policy := library.DefaultTransferPolicy()
	if groups := smallFileGroups(items, false, policy); len(groups) != 0 {
		t.Fatalf("individually these branches are below the small-file threshold: %+v", groups)
	}
	groups := smallFileGroups(items, true, policy)
	if len(groups) != 2 || len(groups[0].indices) != library.TransferSmallFileCount+1 || len(groups[1].indices) != library.TransferSmallFileCount {
		t.Fatalf("expected two complete cross-directory batches: %+v", groups)
	}
	policy.SmallBatchMinFiles, policy.SmallBatchMaxFiles, policy.SmallFileMaxBytes = 2, 3, 1024
	items[0].fingerprint.Bytes = 1025
	groups = smallFileGroups(items[:6], true, policy)
	if len(groups) != 2 || len(groups[0].indices) != 3 || len(groups[1].indices) != 2 || groups[0].indices[0] != 1 {
		t.Fatalf("configured batch limits did not take effect: %+v", groups)
	}
}

func TestRemoteTransferSettingsAndPausedTasksAreVisible(t *testing.T) {
	policy := library.DefaultTransferPolicy()
	profile := remote.Profile{ID: "fixture", Name: "Resource Server"}
	d := &Desktop{remote: remoteState{
		profiles: []remote.Profile{profile},
		host:     remoteHostState{status: remote.HostStatus{TransferPolicy: &policy}, draft: policy},
		connections: map[string]remoteConnection{profile.ID: {
			recoverable: []remote.RecoverableTransfer{{ID: "test", Name: "fixture.bin", Upload: true, Confirmed: 2 << 20}},
		}},
	}}
	tester := ui.NewTester(d.remoteTransferPolicySettings, 800, 680)
	tester.SetLocale("en")
	if save, ok := tester.Access("Save transfer settings"); !ok || !save.Disabled {
		t.Fatalf("unchanged transfer settings should not need saving: %+v", save)
	}
	d.remote.host.draft.SmallBatchMinFiles = 32
	tester.Frame()
	if save, ok := tester.Access("Save transfer settings"); !ok || save.Disabled {
		t.Fatalf("changed valid transfer settings could not be saved: %+v", save)
	}
	tasks := ui.NewTester(d.remoteSyncTasks, 800, 500)
	tasks.SetLocale("en")
	if !tasks.HasText("Resource Server / fixture.bin") {
		t.Fatal("the paused transfer lost its original server or name")
	}
	for _, action := range []string{"Resume", "Discard transfer"} {
		if control, ok := tasks.Access(action); !ok || control.Disabled {
			t.Fatalf("missing paused transfer control %s", action)
		}
	}
}

func TestRemoteUploadSplitsDirectoryAboveArchiveLimit(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "assets")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	size := library.TransferTreeMaxBytes/2 + 4096
	for _, name := range []string{"first.bin", "second.bin"} {
		file, err := os.Create(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(size); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	source, err := library.CaptureImportSource(folder)
	if err != nil {
		t.Fatal(err)
	}
	batch := &remoteUploadBatch{view: remoteBrowser{transfers: remote.TransferCapabilities{Upload: true, UploadTree: true}}}
	items := compareRemoteUploadItem(t.Context(), batch, nil,
		remoteUploadItem{name: "assets", source: source, directory: "target", status: "unknown"}, true)
	if len(items) != 3 || items[0].status != "mkdir" {
		t.Fatalf("expected a folder and two individual files: %+v", items)
	}
	for _, item := range items[1:] {
		if item.status != "new" || item.directory != "target/assets" || item.fingerprint.Bytes != size || item.fingerprint.Directory {
			t.Fatalf("incorrect split item: name %q, destination %q, result %q (%v)", item.name, item.directory, item.status, item.err)
		}
	}
}
