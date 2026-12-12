package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type remoteGitCapability struct {
	files             bool
	generation        string
	writes            bool
	batchRegistration bool
	comparison        bool
	branchHistory     bool
	svn               svnCapabilities
}

type svnCapabilities struct {
	available, comparison, batch, register, remove, commit, add, update, switchLocation bool
}

func localSVNCapabilities(actions []string) svnCapabilities {
	if !sdk.SupportsSVN(actions) {
		return svnCapabilities{}
	}
	return svnCapabilities{available: true, comparison: true, batch: true, register: true,
		remove: true, commit: true, add: true, update: true, switchLocation: true}
}

func readRemoteGit(ctx context.Context, client *remote.Client, workspace remote.Workspace) (remoteGitCapability, []automation.ProviderRequest, error) {
	var catalog automation.ProviderCatalog
	if err := client.CallTool(ctx, "gasset.framework.catalog", workspace, struct{}{}, &catalog); err != nil {
		return remoteGitCapability{}, nil, err
	}
	var capability remoteGitCapability
	for _, view := range catalog.Views {
		if view.Kind == "files" {
			capability.files = true
		}
		if view.Kind == "repository" && view.Owner.ProviderID == gitproject.ProviderID {
			capability.generation = view.Owner.Generation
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
	var svnDiscovers, svnRegisters, svnCompares, svnReadsComparison bool
	for _, tool := range tools {
		hasStatus = hasStatus || tool.Name == "gasset.git.status"
		capability.branchHistory = capability.branchHistory || tool.Name == gitproject.BranchesTool
		capability.writes = capability.writes || tool.Name == "gasset.git.commit"
		discovers = discovers || tool.Name == gitproject.DiscoverRepositoriesTool
		registers = registers || tool.Name == gitproject.RegisterRepositoriesTool
		compares = compares || tool.Name == gitproject.CompareTool
		readsComparison = readsComparison || tool.Name == gitproject.ReadComparisonTool
		switch tool.Name {
		case gitproject.SVNStatusTool:
			capability.svn.available = true
		case gitproject.SVNDiscoverTool:
			svnDiscovers = true
		case gitproject.SVNRegisterManyTool:
			svnRegisters = true
		case gitproject.SVNCompareTool:
			svnCompares = true
		case gitproject.SVNReadComparisonTool:
			svnReadsComparison = true
		case gitproject.SVNCommitTool:
			capability.svn.commit = true
		case "gasset.svn.add":
			capability.svn.add = true
		case "gasset.svn.update":
			capability.svn.update = true
		case "gasset.svn.switch":
			capability.svn.switchLocation = true
		case "gasset.svn.register_repository":
			capability.svn.register = true
		case "gasset.svn.unregister_repository":
			capability.svn.remove = true
		}
	}
	if !hasStatus {
		return remoteGitCapability{files: capability.files}, catalog.ComparisonProviders, nil
	}
	capability.batchRegistration = discovers && registers
	capability.comparison = compares && readsComparison
	capability.svn.batch = svnDiscovers && svnRegisters
	capability.svn.comparison = svnCompares && svnReadsComparison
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
		svn:               view.git.svn,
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
		if !view.git.files {
			return false
		}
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
					filesRetired := current.git.files && !git.files && (current.feature == "" || current.feature == "files")
					current.git = git
					if current.feature == "git" && git.generation == "" {
						d.closeGitPage()
						current.feature = workspaceOverviewPage
					} else if current.feature == "git" {
						d.openRemoteGit(current)
					} else if filesRetired {
						current.feature = workspaceOverviewPage
					}
					state.views[key] = current
				}
			}
			d.scheduleRemoteCatalog()
		})
	})
}
