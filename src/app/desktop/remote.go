package desktop

import (
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

type remoteConnection struct {
	client               *remote.Client
	workspaces           []remote.Workspace
	recoverable          []remote.RecoverableTransfer
	syncPlans            []automation.SyncPlanStatus
	canSyncPlan          bool
	canRunSync           bool
	canListTasks         bool
	canWorkspaceTransfer bool
}

type remoteBrowser struct {
	profile    remote.Profile
	workspace  remote.Workspace
	roots      []remote.Root
	root       remote.Root
	directory  string
	search     string
	applied    string
	offset     int
	sort       library.SortSpec
	extensions []string
	undo       library.UndoToken
	moveUndo   *automation.WorkspaceMoveUndoRequest
	page       remote.Page
	transfers  remote.TransferCapabilities
	feature    string
	git        remoteGitCapability
}

type remoteState struct {
	store           *remote.Profiles
	profiles        []remote.Profile
	connections     map[string]remoteConnection
	taskFeeds       map[string]*remoteTaskFeed
	views           map[string]remoteBrowser
	active          string
	navigation      uint64
	host            remoteHostState
	plugins         remotePluginState
	transfer        remoteTransferState
	uploads         map[string]*remoteUploadBatch
	syncSource      remoteSyncSource
	syncReview      *remoteSyncReview
	recoveryBusy    string
	recoveryStop    context.CancelFunc
	recoveryOpen    bool
	recoveryProfile string
	recoveryError   error
	busy            bool
	done            chan struct{}
	cancel          context.CancelFunc
	request         uint64
	error           error
	editOpen        bool
	editField       string
	draft           remote.Profile
	key             string
	remove          remote.Profile
	confirm         bool
	newFolder       bool
	folderName      string
	itemMutation    remoteItemMutation
	clipboard       remoteFileClipboard
	filter          remoteFileFilter
	catalogTimer    *time.Timer
}

func (d *Desktop) initializeRemote() {
	state := &d.remote
	state.store, state.error = remote.OpenProfiles(d.stateDir)
	if state.store != nil {
		state.profiles = state.store.List()
	}
	state.connections = make(map[string]remoteConnection)
	state.views = make(map[string]remoteBrowser)
}

func (d *Desktop) remoteAction(work func(context.Context) func()) {
	state := &d.remote
	if d.closing || state.busy {
		return
	}
	ctx, cancel := context.WithCancel(d.context)
	state.request++
	request := state.request
	done := make(chan struct{})
	state.done = done
	state.cancel, state.busy, state.error = cancel, true, nil
	go func() {
		defer close(done)
		defer cancel()
		finish := work(ctx)
		d.window.Update(func() {
			if d.closing || request != state.request {
				return
			}
			state.cancel, state.done, state.busy = nil, nil, false
			finish()
		})
	}()
}

func (d *Desktop) remoteSettings(c *ui.Context) {
	state := &d.remote
	disabled := state.busy || state.store == nil
	const inset = 4
	keyRequired := appLabel(c, "remote.key_required")
	edit, remove := appLabel(c, "remote.edit"), appLabel(c, "remote.remove")
	layout := newSettingsRecordLayout(c, settingsContentWidth(c)-2*inset, []string{keyRequired},
		settingsButtonColumn(c, nil, edit), settingsButtonColumn(c, nil, remove))
	ui.Column(c).FillWidth().Padding(4, inset).Gap(8).Children(func() {
		settingsActionRow(c.Key("connection-actions"), func() {
			settingsButton(c.Key("add-connection"), settingsLabel(c, "settings.add_connection")).Disabled(disabled).OnClick(func() {
				state.draft, state.key, state.error = remote.Profile{}, "", nil
				state.editOpen = true
			})
		})
		for _, profile := range state.profiles {
			status := ""
			if profile.NeedsKey() {
				status = keyRequired
			}
			layout.row(c.Key(profile.ID), 44, status, func() {
				settingsLine(c, profile.Name)
				settingsLine(c, profile.Address).TextColor(c.Theme().TextMuted).FontSize(12 * settingsScale(c))
			}, func() {
				layout.button(c.Key("remote-edit"), 0, edit, nil, disabled).OnClick(func() {
					state.draft, state.key, state.error = profile, "", nil
					state.editOpen = true
				})
				layout.button(c.Key("remote-remove"), 1, remove, nil, disabled).OnClick(func() {
					state.remove, state.confirm = profile, true
				})
			})
		}
		if len(state.profiles) == 0 {
			ui.Text(c, settingsLabel(c, "settings.no_connections")).Wrap().Padding(12, 0).TextColor(c.Theme().TextMuted)
		}
		d.remoteStatus(c)

	})
	d.remoteProfileEditor(c)
	if state.confirm && ui.AlertDialog(c, &state.confirm, appLabel(c, "remote.settings.client.remove"),
		state.remove.Name, appLabel(c, "cancel"), appLabel(c, "remote.remove")) == 1 {
		profile := state.remove
		d.remoteAction(func(ctx context.Context) func() {
			removed, err := state.store.Remove(ctx, profile)
			return func() {
				state.error = err
				if removed {
					d.disconnectRemote(profile.ID)
					state.profiles = state.store.List()
					if state.draft.ID == profile.ID {
						state.draft, state.key = remote.Profile{}, ""
					}
				}
			}
		})
	}
}

func (d *Desktop) remoteProfileEditor(c *ui.Context) {
	state := &d.remote
	dialog := ui.Modal(c.Key("connection-editor"), &state.editOpen, func() {
		disabled := state.busy || state.store == nil
		ui.Column(c).Width(480).Padding(24).Gap(10).ClipX().Children(func() {
			title := "settings.add_connection"
			if state.draft.ID != "" {
				title = "settings.edit_connection"
			}
			ui.Text(c, settingsLabel(c, title)).Role(ui.RoleHeading).Level(2).FontSize(18).Bold().Wrap()
			for _, field := range []struct {
				key   string
				value *string
			}{{"name", &state.draft.Name}, {"endpoint", &state.draft.Address}, {"key", &state.key}} {
				ui.Column(c.Key(field.key)).FillWidth().MinWidth(0).Gap(4).Children(func() {
					label := appLabel(c, "remote."+field.key)
					ui.Text(c, label).MinWidth(0).Wrap()
					input := ui.TextInput(c.Key("remote-setting-"+field.key), field.value).FillWidth().MinWidth(0).Label(label).Disabled(disabled)
					if state.editField == "remote."+field.key {
						input.Focus()
						state.editField, d.pluginUI.settings.locatePending = "", false
					}
					if field.key == "endpoint" {
						input.Placeholder("https://server.example/mcp")
					}
					if field.key == "key" {
						input.Password()
						if state.draft.ID != "" && !state.draft.NeedsKey() {
							input.Placeholder(appLabel(c, "remote.key_existing"))
						}
					}
				})
			}
			d.remoteStatus(c)
			settingsActionRow(c.Key("actions"), func() {
				settingsButton(c.Key("cancel"), appLabel(c, "cancel")).Disabled(state.busy).OnClick(func() {
					d.cancelRemoteProfileEditor()
				})
				needsKey := state.draft.ID == "" || state.draft.NeedsKey()
				settingsPrimaryButton(c.Key("remote-save"), appLabel(c, "remote.client_save")).Disabled(disabled || state.draft.Address == "" || needsKey && state.key == "").OnClick(d.saveRemoteProfile)
			})
		})
	})
	if dialog.Dismissed() {
		d.cancelRemoteProfileEditor()
	}
}

func (d *Desktop) cancelRemoteProfileEditor() {
	state := &d.remote
	state.editOpen, state.editField = false, ""
	state.draft, state.key, state.error = remote.Profile{}, "", nil
}

func (d *Desktop) saveRemoteProfile() {
	state := &d.remote
	draft, key := state.draft, state.key
	var previous remote.Profile
	if index := slices.IndexFunc(state.profiles, func(item remote.Profile) bool { return item.ID == draft.ID }); index >= 0 {
		previous = state.profiles[index]
	}
	d.remoteAction(func(ctx context.Context) func() {
		saved, client, workspaces, err := state.store.Save(ctx, previous, draft.Name, draft.Address, key)
		connection := describeRemoteTasks(ctx, client, workspaces)
		if ctx.Err() != nil && client != nil {
			client.Close()
		}
		return func() {
			state.error = err
			if saved.ID == "" {
				return
			}
			state.profiles = state.store.List()
			state.draft, state.key, state.editOpen = remote.Profile{}, "", false
			if client != nil {
				d.disconnectRemote(saved.ID)
				state.connections[saved.ID] = connection
				d.watchRemoteTasks(saved.ID, connection)
			} else {
				for key, view := range state.views {
					if view.profile.ID == saved.ID {
						view.profile = saved
						state.views[key] = view
					}
				}
			}
		}
	})
}

func (d *Desktop) disconnectRemote(id string) {
	state := &d.remote
	if state.syncSource.profile == id {
		state.syncSource = remoteSyncSource{}
	}
	if state.syncReview != nil && state.syncReview.profile == id {
		state.syncReview.open = false
	}
	if state.recoveryProfile == id {
		state.recoveryOpen = false
	}
	d.stopRemoteTaskFeed(id)
	if connection, exists := state.connections[id]; exists {
		connection.client.Close()
		delete(state.connections, id)
	}
	for key, view := range state.views {
		if view.profile.ID == id {
			d.dismissRemoteUploadBatch(key)
			if state.clipboard.view == key {
				state.clipboard = remoteFileClipboard{}
			}
			delete(state.views, key)
			if state.active == key {
				d.leaveRemote()
			}
		}
	}
}

func (d *Desktop) openRemoteProfileSettings(profile remote.Profile) {
	d.navigateSettingsPage("remote_client", func() {
		d.remote.draft, d.remote.key, d.remote.error = profile, "", nil
		d.remote.editOpen = true
		d.pluginUI.show = true
	})
}

func (d *Desktop) connectRemoteProfile(profile remote.Profile) {
	state := &d.remote
	d.remoteAction(func(ctx context.Context) func() {
		client, workspaces, err := state.store.Connect(ctx, profile)
		connection := describeRemoteTasks(ctx, client, workspaces)
		if ctx.Err() != nil && client != nil {
			client.Close()
		}
		return func() {
			state.error = err
			if err != nil {
				d.handleRemoteError(profile.ID, err)
				return
			}
			if old, exists := state.connections[profile.ID]; exists {
				if old.client.Identity() != client.Identity() {
					d.disconnectRemote(profile.ID)
				} else {
					old.client.Close()
					for key, view := range state.views {
						if view.profile.ID == profile.ID && !slices.ContainsFunc(workspaces, func(workspace remote.Workspace) bool {
							return workspace.Open && workspace.ID == view.workspace.ID && workspace.Generation == view.workspace.Generation
						}) {
							delete(state.views, key)
							if state.active == key {
								d.leaveRemote()
							}
						}
					}
				}
			}
			state.connections[profile.ID] = connection
			d.watchRemoteTasks(profile.ID, connection)
		}
	})
}

func remoteViewKey(profile remote.Profile, workspace remote.Workspace) string {
	return profile.ID + "/" + workspace.ID + "/" + workspace.Generation
}

func (d *Desktop) leaveRemote() {
	state := &d.remote
	state.navigation++
	if state.catalogTimer != nil {
		state.catalogTimer.Stop()
		state.catalogTimer = nil
	}
	if d.git.scope.Connection != nil {
		d.closeGitPage()
	}
	state.active = ""
	state.newFolder, state.folderName = false, ""
	state.itemMutation = remoteItemMutation{}
	state.filter = remoteFileFilter{}
	state.host = remoteHostState{}
	state.plugins = remotePluginState{}
	state.transfer = remoteTransferState{}
	if state.cancel != nil && !d.pluginUI.show {
		state.cancel()
	}
}

func (d *Desktop) handleRemoteError(profileID string, err error) {
	if errors.Is(err, remote.ErrPermission) || errors.Is(err, remote.ErrStale) {
		d.disconnectRemote(profileID)
	}
}

func (d *Desktop) openRemoteWorkspace(profile remote.Profile, workspace remote.Workspace) {
	state := &d.remote
	connection, connected := state.connections[profile.ID]
	if !connected {
		return
	}
	key := remoteViewKey(profile, workspace)
	if _, alreadyOpen := state.views[key]; alreadyOpen {
		d.activateRemote(key)
		return
	}
	navigation := state.navigation
	current := func() bool {
		connected, present := state.connections[profile.ID]
		return state.navigation == navigation && present && connected.client == connection.client
	}
	d.remoteAction(func(ctx context.Context) func() {
		if !workspace.Open {
			var err error
			workspace, err = connection.client.OpenWorkspace(ctx, workspace.ID)
			if err != nil {
				return func() {
					if current() {
						state.error = err
					}
				}
			}
		}
		result := remoteBrowser{profile: profile, workspace: workspace, sort: library.DefaultSort()}
		roots, err := connection.client.Roots(ctx, workspace)
		result.roots = roots
		if len(roots) > 0 && err == nil {
			result.root, result.directory = roots[0], roots[0].AllowedPaths[0]
			result.page, err = connection.client.Browse(ctx, workspace, result.root, result.directory, "", 0)
			if err == nil {
				discovery, cancel := context.WithTimeout(ctx, 3*time.Second)
				result.transfers, _ = connection.client.TransferCapabilities(discovery, workspace)
				cancel()
				err = ctx.Err()
			}
		}
		if err == nil {
			discovery, cancel := context.WithTimeout(ctx, 4*time.Second)
			result.git, _, _ = readRemoteGit(discovery, connection.client, workspace)
			cancel()
		}
		return func() {
			if !current() {
				return
			}
			state.error = err
			if err != nil {
				d.handleRemoteError(profile.ID, err)
				return
			}
			key := remoteViewKey(profile, workspace)
			connection = state.connections[profile.ID]
			for i, item := range connection.workspaces {
				if item.ID == workspace.ID {
					connection.workspaces[i] = workspace
					break
				}
			}
			state.connections[profile.ID] = connection
			state.views[key] = result
			d.activateRemote(key)
		}
	})
}

func (d *Desktop) remoteBrowse(view remoteBrowser, root remote.Root, directory, search string, offset int) {
	state := &d.remote
	connection, connected := state.connections[view.profile.ID]
	if !connected {
		return
	}
	key := remoteViewKey(view.profile, view.workspace)
	d.remoteAction(func(ctx context.Context) func() {
		page, err := connection.client.BrowseSorted(ctx, view.workspace, root, directory, search, offset, view.sort.Normalized(), view.extensions...)
		return func() {
			state.error = err
			if err != nil {
				d.handleRemoteError(view.profile.ID, err)
				return
			}
			view.root, view.directory, view.search, view.applied, view.offset, view.page =
				root, directory, search, search, offset, page
			state.views[key] = view
		}
	})
}

func (d *Desktop) remoteStatus(c *ui.Context) {
	state := &d.remote
	if state.busy {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			label := appLabel(c, "remote.wait")
			if state.transfer.running {
				label = state.transfer.name
				if state.transfer.total > 0 {
					label += " · " + byteSize(state.transfer.completed) + " / " + byteSize(state.transfer.total)
				}
			}
			ui.Text(c, label).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0)
			action := "cancel"
			if state.transfer.running && state.views[state.active].transfers.Resumable {
				action = "remote.sync.pause"
			}
			ui.Button(c, appLabel(c, action)).OnClick(func() {
				if state.cancel != nil {
					state.cancel()
				}
			})
		})
	} else if state.error != nil && !errors.Is(state.error, context.Canceled) {
		ui.Text(c, state.error.Error()).Wrap().TextColor(c.Theme().Danger)
	}
}

func (d *Desktop) remoteFiles(c *ui.Context) {
	state := &d.remote
	view := state.views[state.active]
	labels := func(key string) string { return appLabel(c, "remote."+key) }
	ui.Column(c.Key(state.active)).Fill().Padding(14).Gap(10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, view.profile.Name+" / "+view.workspace.Name).Grow(1).SingleLine()
			d.remoteUploadControl(c, view)
			d.remoteSyncControl(c, view)
			if view.page.Complete && view.transfers.Inspect && view.root.ID != "" {
				title := appLabel(c, "remote.batch.compare_download_folder")
				shellRow(c.Key("remote-compare-download"), title, nil, false).Disabled(state.busy).
					OnClick(func() { d.chooseRemoteDownloadComparison(view, title) })
			}
			if view.page.Filterable {
				shellRow(c.Key("remote-filter"), filesLabel(c, "filter"), nil, len(view.extensions) != 0).
					Disabled(state.busy).OnClick(func() { d.openRemoteFileFilter(view) })
			}
			if view.page.NewFolder {
				shellRow(c.Key("remote-new-folder"), appLabel(c, "file.create"), nil, false).Disabled(state.busy).
					OnClick(func() { state.newFolder, state.folderName = true, "" })
			}
			if view.page.NewFolder && (view.undo != "" || view.moveUndo != nil) {
				shellRow(c.Key("remote-undo"), appLabel(c, "icon.undo"), nil, false).Disabled(state.busy).
					OnClick(func() { d.runRemoteItemMutation(view, remoteItemMutation{action: library.Undo}) })
			}
			if d.canPasteRemoteClipboard(view) {
				shellRow(c.Key("remote-paste"), appLabel(c, "file.paste"), nil, false).Disabled(state.busy).
					OnClick(func() {
						state.itemMutation = remoteItemMutation{action: state.clipboard.action, entry: state.clipboard.entry,
							clipboard: state.clipboard, open: true}
					})
			}
			if view.page.Sortable {
				shellRow(c.Key("remote-sort"), appLabel(c, "sort"), nil, false).Disabled(state.busy).
					PopoverMenuButton(func(menu *ui.Menu) {
						fileSortChoices(c, view.sort, func(sort library.SortSpec) {
							sorted := view
							sorted.sort = sort
							d.remoteBrowse(sorted, view.root, view.directory, view.applied, 0)
						}, func(id, label string, checked bool) bool {
							return menu.Item(label).ID(id).Checked(checked).Chosen()
						}, menu.Separator)
					})
			}
			d.iconRow(c.Key("remote-refresh"), labels("refresh"), "refresh", false, false).Disabled(state.busy || view.root.ID == "").OnClick(func() {
				d.remoteBrowse(view, view.root, view.directory, view.applied, view.offset)
			})
		})
		d.remoteStatus(c)
		d.remoteNewFolderDialog(c, view)
		d.remoteItemMutationDialog(c, view)
		d.remoteFileFilterDialog(c, view)
		d.remoteTransferFeedback(c, view)
		d.remoteUploadBatchFeedback(c)
		if view.root.ID == "" {
			ui.Text(c, labels("empty")).TextColor(c.Theme().TextMuted)
			return
		}
		parent := path.Dir(view.directory)
		if parent == "." {
			parent = ""
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			location := view.root.Name
			if view.directory != "" {
				location += "/" + view.directory
			}
			scopes := 0
			for _, root := range view.roots {
				scopes += len(root.AllowedPaths)
			}
			if scopes > 1 {
				d.remoteRootChoice(c, view)
			}
			d.iconRow(c.Key("remote-up"), labels("up"), "up", false, false).
				Disabled(state.busy || view.directory == "" || !view.root.Contains(parent)).OnClick(func() {
				d.remoteBrowse(view, view.root, parent, "", 0)
			})
			ui.Text(c.Key("remote-location-path"), location).MinWidth(0).SingleLine().TextColor(c.Theme().TextMuted)
			ui.Spacer(c)
			search := func() { d.remoteBrowse(view, view.root, view.directory, strings.TrimSpace(view.search), 0) }
			ui.SearchField(c.Key("remote-search"), &view.search).Width(190).Shrink(1).MinWidth(42).
				Bind(&d.shortcutFocus.remote).
				Label(labels("search")).Placeholder(labels("search")).Disabled(state.busy).OnSubmit(search).
				OnChange(func() { state.views[state.active] = view })
			if !d.terminalFocused(c) && !state.busy {
				bindShortcut(c, "search", func() { d.shortcutFocus.remote.Focus(c) })
			}
			shellRow(c.Key("remote-search-action"), labels("search.apply"), nil, false).Disabled(state.busy).OnClick(search)
		})
		ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
		fileList := ui.Scroll(c.Key("remote-files")).FillWidth().Grow(1).MinHeight(0)
		d.remoteUploadDrop(c, fileList, view, view.directory)
		fileList.Children(func() {
			for _, entry := range view.page.Entries {
				row := ui.Row(c.Key(entry.Path)).FillWidth().Gap(8).Height(30).AlignItems(ui.Center)
				download := remoteCanDownload(view, entry)
				registerGit := entry.Kind == "directory" && (view.git.writes || view.git.svn.register)
				mutable := view.page.NewFolder && entry.AssetID > 0 && entry.Revision != ""
				copyable := mutable || view.transfers.SFTP && download && entry.AssetID > 0 && entry.Revision != ""
				if download || registerGit || mutable || copyable {
					row.ContextMenu(func(menu *ui.Menu) {
						if copyable {
							for _, option := range []struct {
								label  string
								action library.Action
							}{{"file.copy", library.Copy}, {"file.cut", library.Move}} {
								if option.action == library.Move && !mutable {
									continue
								}
								if menu.Item(appLabel(c, option.label)).ID("remote-clipboard-" + string(option.action)).Disabled(state.busy).Chosen() {
									state.clipboard = remoteFileClipboard{view: remoteViewKey(view.profile, view.workspace),
										entry: entry, action: option.action, root: view.root}
								}
							}
						}
						if mutable {
							for _, action := range []library.Action{library.Rename, library.Delete} {
								label := surfaceLabel(c.Locale(), actionLabelKey(action))
								if menu.Item(label).ID("remote-" + string(action)).Disabled(state.busy).Chosen() {
									d.window.Update(func() {
										if state.active == remoteViewKey(view.profile, view.workspace) {
											state.itemMutation = remoteItemMutation{action: action, entry: entry, name: entry.Name, open: true}
										}
									})
								}
							}
						}
						if download {
							label := "transfer.download"
							if entry.Kind == "directory" {
								label = "transfer.download_folder"
							}
							title := labels(label)
							if menu.Item(title).ID("remote-download").Disabled(state.busy).Chosen() {
								d.window.Update(func() { d.chooseRemoteDownload(view, entry, title) })
							}
						}
						if registerGit && menu.Item(gitLabel(c, "add_project")).ID("git-add-project").Disabled(state.busy).Chosen() {
							key := remoteViewKey(view.profile, view.workspace)
							d.window.Update(func() {
								if state.active == key {
									current := state.views[key]
									d.beginGitScopeRegistration(d.remoteGitScope(current), current.workspace.Name, view.root.ID, entry.Path)
								}
							})
						}
					})
				}
				if entry.Kind == "directory" {
					d.remoteUploadDrop(c, row, view, entry.Path)
				} else if view.transfers.Upload || view.transfers.UploadTree {
					_ = row.DroppedFiles()
				}
				row.Children(func() {
					if entry.Kind == "directory" {
						d.iconRow(c, entry.Name, "folder", false, false).FillWidth().Disabled(state.busy).OnClick(func() {
							d.remoteBrowse(view, view.root, entry.Path, "", 0)
						})
					} else {
						d.applicationIcon(c, "file", 16)
						ui.Text(c, entry.Name).Grow(1).SingleLine()
						ui.Text(c, byteSize(entry.Bytes)).TextColor(c.Theme().TextMuted)
					}
				})
			}
			if len(view.page.Entries) == 0 {
				ui.Text(c, labels("no_entries")).TextColor(c.Theme().TextMuted)
			}
		})
		if !view.page.Complete {
			ui.Text(c, labels("partial")).TextColor(c.Theme().TextMuted)
		}
		if view.page.HasMore || view.offset > 0 {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Button(c, labels("previous")).Disabled(state.busy || view.offset == 0).OnClick(func() {
					d.remoteBrowse(view, view.root, view.directory, view.applied, max(0, view.offset-remote.PageSize))
				})
				ui.Text(c, strconv.Itoa(view.offset+1)+"–"+strconv.Itoa(view.offset+len(view.page.Entries))).TextColor(c.Theme().TextMuted)
				ui.Button(c, labels("next")).Disabled(state.busy || !view.page.HasMore).OnClick(func() {
					d.remoteBrowse(view, view.root, view.directory, view.applied, view.offset+remote.PageSize)
				})
			})
		}
	})
}

func (d *Desktop) remoteNewFolderDialog(c *ui.Context, view remoteBrowser) {
	state := &d.remote
	create := func() {
		connection, connected := state.connections[view.profile.ID]
		name := strings.TrimSpace(state.folderName)
		if !connected || state.busy || !view.page.NewFolder || !validRemoteFolderName(name) {
			return
		}
		state.newFolder = false
		key := state.active
		d.remoteAction(func(ctx context.Context) func() {
			var receipt library.Receipt
			err := connection.client.CallTool(ctx, "file_action", view.workspace, automation.ActionRequest{
				Action: library.NewFolder, DestinationRoot: view.root.ID, DestinationFolder: view.directory, Name: name,
			}, &receipt)
			var page remote.Page
			var refreshed bool
			if err == nil {
				page, refreshed = refreshRemoteDirectory(ctx, connection.client, view, path.Join(view.directory, name), true)
			}
			return func() {
				if state.active != key {
					return
				}
				state.error = err
				current := state.views[key]
				if err == nil {
					current.undo = receipt.UndoToken
				}
				if refreshed {
					current.page = page
				}
				state.views[key] = current
			}
		})
	}
	ui.Modal(c.Key("remote-new-folder-dialog"), &state.newFolder, func() {
		ui.Column(c).Width(420).Padding(16).Gap(10).Children(func() {
			ui.Text(c, appLabel(c, "file.create")).Bold()
			ui.Text(c, view.profile.Name+" / "+view.workspace.Name+" / "+path.Join(view.root.Name, view.directory)).Wrap()
			ui.TextInput(c.Key("remote-folder-name"), &state.folderName).FillWidth().Label(filesLabel(c, "column.name"))
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				ui.Button(c.Key("remote-folder-cancel"), appLabel(c, "cancel")).OnClick(func() { state.newFolder = false })
				ui.PrimaryButton(c.Key("remote-folder-create"), appLabel(c, "file.create")).
					Disabled(!validRemoteFolderName(strings.TrimSpace(state.folderName))).OnClick(create)
			})
		})
	})
}

func validRemoteFolderName(name string) bool {
	return !strings.HasPrefix(name, ".") && library.ValidTransferPath(name) && library.ValidName(name)
}

func (d *Desktop) remoteRootChoice(c *ui.Context, view remoteBrowser) {
	title := view.root.Name
	for _, base := range view.root.AllowedPaths {
		if base != "" && (view.directory == base || strings.HasPrefix(view.directory, base+"/")) {
			title += "/" + base
			break
		}
	}
	ui.MenuButton(c.Key("remote-root"), title, func(menu *ui.Menu) {
		for _, root := range view.roots {
			for _, base := range root.AllowedPaths {
				label := root.Name
				if base != "" {
					label += "/" + base
				}
				if menu.Item(label).ID(root.ID + "/" + base).Chosen() {
					d.window.Update(func() { d.remoteBrowse(view, root, base, "", 0) })
				}
			}
		}
	}).Width(170).Shrink(1).MinWidth(65).Disabled(d.remote.busy)
}
