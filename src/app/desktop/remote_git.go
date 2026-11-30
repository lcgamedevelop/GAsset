package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
)

type remoteGitCapability struct {
	generation        string
	writes            bool
	batchRegistration bool
	comparison        bool
	branchHistory     bool
}

func readRemoteGit(ctx context.Context, client *remote.Client, workspace remote.Workspace) (remoteGitCapability, []automation.ProviderRequest, error) {
	var catalog automation.ProviderCatalog
	if err := client.CallTool(ctx, "gasset.framework.catalog", workspace, struct{}{}, &catalog); err != nil {
		return remoteGitCapability{}, nil, err
	}
	var capability remoteGitCapability
	for _, view := range catalog.Views {
		if view.Kind == "repository" && view.Owner.ProviderID == gitproject.ProviderID {
			capability.generation = view.Owner.Generation
			break
		}
	}
	if capability.generation == "" {
		return capability, catalog.ComparisonProviders, nil
	}
	tools, err := client.Tools(ctx, workspace)
	if err != nil {
		return remoteGitCapability{}, nil, err
	}
	var hasStatus, discovers, registers, compares, readsComparison bool
	for _, tool := range tools {
		hasStatus = hasStatus || tool.Name == "gasset.git.status"
		capability.branchHistory = capability.branchHistory || tool.Name == gitproject.BranchesTool
		capability.writes = capability.writes || tool.Name == "gasset.git.commit"
		discovers = discovers || tool.Name == gitproject.DiscoverRepositoriesTool
		registers = registers || tool.Name == gitproject.RegisterRepositoriesTool
		compares = compares || tool.Name == gitproject.CompareTool
		readsComparison = readsComparison || tool.Name == gitproject.ReadComparisonTool
	}
	if !hasStatus {
		return remoteGitCapability{}, catalog.ComparisonProviders, nil
	}
	capability.batchRegistration = discovers && registers
	capability.comparison = compares && readsComparison
	return capability, catalog.ComparisonProviders, nil
}

func (d *Desktop) activateRemote(key string) {
	view := d.remote.views[key]
	d.suspendDocumentPage()
	d.closeGitPage()
	if d.remote.active != key {
		d.remote.newFolder, d.remote.folderName = false, ""
		d.remote.itemMutation = remoteItemMutation{}
		d.remote.filter = remoteFileFilter{}
	}
	d.remote.active = key
	if view.feature == "git" {
		d.openRemoteGit(view)
	}
	d.scheduleRemoteCatalog()
}

func (d *Desktop) openRemoteGit(view remoteBrowser) bool {
	scope := d.remoteGitScope(view)
	if !scope.assigned() || scope.Generation == "" {
		return false
	}
	d.openGitScope(scope)
	return d.git.show
}

func (d *Desktop) remoteGitScope(view remoteBrowser) gitScope {
	connection := d.remote.connections[view.profile.ID]
	return gitScope{
		mcpTarget:  mcpTarget{Connection: connection.client, Workspace: view.workspace},
		Generation: view.git.generation, ReadOnly: !view.git.writes, Site: view.profile.Name,
		BatchRegistration: view.git.batchRegistration,
		Comparison:        view.git.comparison,
		BranchHistory:     view.git.branchHistory,
	}
}

func (d *Desktop) selectRemoteFeature(id string) bool {
	key := d.remote.active
	view, ok := d.remote.views[key]
	if !ok {
		return false
	}
	switch id {
	case "files":
		d.closeGitPage()
	case "git":
		if !d.openRemoteGit(view) {
			return false
		}
	default:
		return false
	}
	view.feature = id
	d.remote.views[key] = view
	return true
}

func (d *Desktop) scheduleRemoteCatalog() {
	state := &d.remote
	if state.catalogTimer != nil {
		state.catalogTimer.Stop()
		state.catalogTimer = nil
	}
	view, ok := state.views[state.active]
	connection := state.connections[view.profile.ID].client
	if !ok || connection == nil || d.closing || d.window == nil {
		return
	}
	key := state.active
	state.catalogTimer = time.AfterFunc(3*time.Second, func() {
		ctx, cancel := context.WithTimeout(d.context, 4*time.Second)
		defer cancel()
		git, comparing, err := readRemoteGit(ctx, connection, view.workspace)
		d.window.Update(func() {
			if d.closing || state.active != key || state.connections[view.profile.ID].client != connection {
				return
			}
			if err == nil {
				if d.git.scope.Connection == connection {
					d.retireGitComparison(func(id, generation string) bool {
						return slices.Contains(comparing, automation.ProviderRequest{ID: id, Generation: generation})
					})
				}
				current := state.views[key]
				if current.git != git {
					current.git = git
					if current.feature == "git" && git.generation == "" {
						d.closeGitPage()
						current.feature = "files"
					} else if current.feature == "git" {
						d.openRemoteGit(current)
					}
					state.views[key] = current
				}
			}
			d.scheduleRemoteCatalog()
		})
	})
}
