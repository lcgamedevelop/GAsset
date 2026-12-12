package desktop

import (
	"context"
	"path"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

type remoteFileView struct {
	grid         ui.GridState
	cursor       int
	selected     string
	thumbnails   bool
	info         bool
	restoreFocus bool
	split        float32
}

func remoteFileSelection(view remoteBrowser) (remote.Entry, bool) {
	for _, entry := range view.page.Entries {
		if entry.Path == view.fileView.selected && entry.Kind == "file" {
			return entry, true
		}
	}
	return remote.Entry{}, false
}

func (d *Desktop) remoteThumbnailControls(c *ui.Context, view remoteBrowser) {
	presentation := view.fileView
	_, selected := remoteFileSelection(view)
	shellRow(c.Key("remote-file-info"), filesLabel(c, "preview.info"), nil, presentation.info).
		Disabled(!selected).OnClick(func() {
		presentation.info = !presentation.info
		presentation.restoreFocus = !presentation.info
	})
	if view.thumbnails {
		shellRow(c.Key("remote-file-details"), filesLabel(c, "preview.details"), nil, !presentation.thumbnails).
			OnClick(func() { presentation.thumbnails = false })
		shellRow(c.Key("remote-file-thumbnails"), filesLabel(c, "preview.thumbnails"), nil, presentation.thumbnails).
			OnClick(func() { presentation.thumbnails = true })
	}
}

func (d *Desktop) remoteFileResults(c *ui.Context, view remoteBrowser, available float32) {
	presentation := view.fileView
	selected, found := remoteFileSelection(view)
	if !found {
		presentation.info = false
	}
	results := func() {
		if view.thumbnails && presentation.thumbnails {
			d.remoteThumbnailGrid(c, view)
		} else {
			d.remoteFileDetails(c, view)
		}
	}
	if !presentation.info {
		results()
		return
	}
	closeInspector := func() {
		presentation.info = false
		presentation.restoreFocus = true
	}
	c.OnWindowShortcut(0, ui.KeyEscape, closeInspector)
	if available < fileInfoMinimumWidth {
		d.remoteFileInspector(c, view, selected, true, closeInspector)
		return
	}
	room := available - paneDividerWidth
	ratio := presentation.split
	if ratio == 0 {
		ratio = fileInfoSplitRatio
	}
	fit := func(value float32) float32 {
		return min(max(value, fileInfoListMinimum), room-fileInfoPanelMinimum)
	}
	first := fit(room * ratio)
	ui.Split(c.Key("remote-file-info-split"), &first, results, func() {
		d.remoteFileInspector(c, view, selected, false, closeInspector)
	}).Grow(1).FillWidth().MinWidth(0).MinHeight(0).SplitReset(fit(room * fileInfoSplitRatio)).
		OnChange(func() {
			presentation.split = fit(first) / room
			c.Invalidate()
		})
}

func (d *Desktop) remoteThumbnailGrid(c *ui.Context, view remoteBrowser) {
	presentation := view.fileView
	entries := view.page.Entries
	presentation.cursor = slices.IndexFunc(entries, func(entry remote.Entry) bool {
		return presentation.selected != "" && entry.Path == presentation.selected
	})
	grid := &presentation.grid
	grid.Key = func(i int) any { return entries[i].Path }
	grid.Label = func(i int) string { return entries[i].Name }
	grid.Selected = &presentation.cursor
	if len(entries) == 0 {
		ui.Column(c).Grow(1).FillWidth().Children(func() {
			ui.Text(c, appLabel(c, "remote.no_entries")).TextColor(c.Theme().TextMuted)
		})
		return
	}
	tile := float32(d.pluginUI.settings.fileSizes().tile)
	cover := max(48, tile*.62)
	parent := ui.GridView(c.Key("remote-preview-grid"), grid, len(entries), max(96, tile), cover+52, func(i int) {
		entry := entries[i]
		colors := paletteColors(c)
		column := ui.Column(c.Key(entry.Path)).Fill().MinWidth(0).Gap(3).Padding(5).Clip().Background(colors.surface)
		selected := presentation.selected == entry.Path
		if selected {
			column.Background(colors.selected)
		}
		d.remoteFileActions(c, view, entry, column)
		column.OnClick(func() {
			presentation.selected, presentation.cursor = entry.Path, i
			grid.Handle.Focus(c)
		})
		if column.DoubleClicked() {
			d.activateRemoteFile(c, view, entry)
		}
		column.Children(func() {
			display := ui.Column(c).FillWidth().Height(cover).Center().Background(colors.raised)
			var thumbnail assetInspection
			if display.InView() {
				thumbnail, _ = d.connectedThumbnail(view, entry, false)
			}
			display.Children(func() {
				d.thumbnailBody(c, thumbnail, entry.Name, func() { d.remoteFileIcon(c, entry, cover*.45) }, cover)
			})
			ui.Text(c, entry.Name).FillWidth().SingleLine()
			caption := thumbnailStatus(c, thumbnail)
			if caption == "" {
				caption = remotePreviewCaption(c, view, entry)
			}
			ui.Text(c, caption).TextColor(colors.muted).FontSize(11).FillWidth().SingleLine()
		})
	}).Grow(1).FillWidth().MinHeight(0).OnChange(func() {
		if presentation.cursor >= 0 && presentation.cursor < len(entries) {
			presentation.selected = entries[presentation.cursor].Path
		}
	}).OnSubmit(func() {
		if presentation.cursor >= 0 && presentation.cursor < len(entries) {
			d.activateRemoteFile(c, view, entries[presentation.cursor])
		}
	})
	d.remoteUploadDrop(c, parent, view, view.directory)
	if presentation.restoreFocus {
		if presentation.cursor >= 0 {
			grid.ScrollIntoView(presentation.cursor)
			grid.Handle.Focus(c)
		}
		presentation.restoreFocus = false
	}
}

func (d *Desktop) remoteFileDetails(c *ui.Context, view remoteBrowser) {
	state, presentation := &d.remote, view.fileView
	fileList := ui.Scroll(c.Key("remote-files")).FillWidth().Grow(1).MinHeight(0)
	d.remoteUploadDrop(c, fileList, view, view.directory)
	fileList.Children(func() {
		for _, entry := range view.page.Entries {
			row := ui.Row(c.Key(entry.Path)).FillWidth().Gap(8).Height(30).AlignItems(ui.Center)
			handle := ui.Local(row, "row-focus", func() ui.Handle { return ui.Handle{} })
			row.Bind(handle).Focusable().Label(entry.Name).Role(ui.RoleButton)
			if presentation.selected == entry.Path {
				row.Background(paletteColors(c).selected)
				if presentation.restoreFocus {
					handle.Focus(c)
					presentation.restoreFocus = false
				}
			}
			d.remoteFileActions(c, view, entry, row)
			row.OnClick(func() { presentation.selected = entry.Path })
			row.OnSubmit(func() { d.activateRemoteFile(c, view, entry) })
			row.Children(func() {
				if entry.Kind == "directory" {
					d.iconRow(c, entry.Name, "folder", false, false).FillWidth().Disabled(state.busy).OnClick(func() {
						d.remoteBrowse(view, view.root, entry.Path, "", 0)
					})
				} else {
					d.remoteFileIcon(c, entry, 16)
					ui.Text(c, entry.Name).Grow(1).SingleLine()
					ui.Text(c, byteSize(entry.Bytes)).TextColor(c.Theme().TextMuted)
				}
			})
		}
		if len(view.page.Entries) == 0 {
			ui.Text(c, appLabel(c, "remote.no_entries")).TextColor(c.Theme().TextMuted)
		}
	})
}

func (d *Desktop) activateRemoteFile(c *ui.Context, view remoteBrowser, entry remote.Entry) {
	if d.remote.busy {
		return
	}
	if entry.Kind == "directory" {
		d.remoteBrowse(view, view.root, entry.Path, "", 0)
	} else {
		view.fileView.selected, view.fileView.info = entry.Path, true
		c.Invalidate()
	}
}

func (d *Desktop) remoteFileActions(c *ui.Context, view remoteBrowser, entry remote.Entry, row ui.Element) {
	state := &d.remote
	download := remoteCanDownload(view, entry)
	registerGit := entry.Kind == "directory" && (view.git.writes || view.git.svn.register)
	mutable := view.page.NewFolder && entry.AssetID > 0 && entry.Revision != ""
	copyable := mutable || view.transfers.SFTP && download && entry.AssetID > 0 && entry.Revision != ""
	if entry.Kind == "directory" {
		d.remoteUploadDrop(c, row, view, entry.Path)
	} else if view.transfers.Upload || view.transfers.UploadTree {
		_ = row.DroppedFiles()
	}
	if entry.Kind != "file" && !download && !registerGit && !mutable && !copyable {
		return
	}
	row.ContextMenu(func(menu *ui.Menu) {
		if entry.Kind == "file" && menu.Item(filesLabel(c, "inspector")).ID("remote-file-information").Chosen() {
			d.activateRemoteFile(c, view, entry)
		}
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
			title := appLabel(c, "remote."+label)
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

func (d *Desktop) remoteFileIcon(c *ui.Context, entry remote.Entry, size float32) {
	file := library.Entry{Name: entry.Name, Type: entry.Type, Directory: entry.Kind == "directory"}
	if !file.Directory && file.Type.Provider == "" && d.providers != nil {
		file.Type = d.providers.ClassifyExtension(entry.Name)
	}
	d.drawAssetIcon(c, file, size)
}

func remotePreviewCaption(c *ui.Context, view remoteBrowser, entry remote.Entry) string {
	if view.applied != "" {
		folder := path.Dir(entry.Path)
		if folder != "." {
			return folder
		}
	}
	if entry.Kind == "directory" {
		return filesLabel(c, "folder")
	}
	if entry.Type.Label != "" && entry.Type.Provider != "Unregistered" {
		return fileTypeLabel(c, library.Entry{Name: entry.Name, Type: entry.Type})
	}
	return byteSize(entry.Bytes)
}

func (d *Desktop) connectedThumbnail(view remoteBrowser, entry remote.Entry, inspector bool) (assetInspection, previewIdentity) {
	connection := d.remote.connections[view.profile.ID].client
	if connection == nil || !view.thumbnails || entry.Kind != "file" || entry.AssetID <= 0 || entry.Revision == "" {
		return assetInspection{}, previewIdentity{}
	}
	access := connection.Identity()
	id := previewIdentity{
		scope: remoteViewKey(view.profile, view.workspace) + ":" + view.workspace.Generation + ":" + access.StartupID + ":" + access.GrantRevision,
		root:  view.root.ID, path: entry.Path, id: entry.AssetID, revision: entry.Revision,
		provider: entry.Type.Provider + ":" + entry.Type.ID,
	}
	key := previewViewKey{previewIdentity: id, inspector: inspector}
	var cache *thumbnails.Service
	if d.runtime != nil {
		cache = d.runtime.Thumbnails
	}
	state := d.observeThumbnail(key, d.context, func(ctx context.Context, update func(remote.PreviewState)) (thumbnails.Artifact, error) {
		return connection.Thumbnail(ctx, view.workspace, view.root, entry, !inspector, cache, update)
	})
	return state, id
}

func (d *Desktop) remoteFileInspector(c *ui.Context, view remoteBrowser, entry remote.Entry, compact bool, closeInspector func()) {
	colors := paletteColors(c)
	state, identity := d.connectedThumbnail(view, entry, true)
	workspaceFrame(c, ui.Column(c.Key("remote-file-inspector"))).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).Height(34).FillWidth().Shrink(0).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			if compact {
				explorerToolbarButton(c.Key("back-remote-file"), d.customIcons(), filesLabel(c, "preview.back"), "back", 28, false).
					OnClick(closeInspector)
			}
			ui.Text(c, filesLabel(c, "inspector")).Grow(1).SingleLine()
			explorerToolbarButton(c.Key("close-remote-file"), d.customIcons(), filesLabel(c, "inspector.close"), "close", 28, false).
				OnClick(closeInspector)
		})
		ui.Box(c).Height(1).FillWidth().Background(colors.divider)
		ui.Scroll(c.Key("remote-file-information-body")).Grow(1).FillWidth().MinHeight(0).Padding(10).Gap(6).Children(func() {
			ui.Column(c).FillWidth().Height(150).Center().Background(colors.raised).Children(func() {
				d.thumbnailBody(c, state, entry.Name, func() { d.remoteFileIcon(c, entry, 42) }, 110)
			})
			ui.Text(c, entry.Name).FillWidth().Wrap().Bold()
			ui.Text(c, remotePreviewCaption(c, remoteBrowser{}, entry)).FillWidth().Wrap().TextColor(colors.muted)
			ui.Text(c, byteSize(entry.Bytes)).TextColor(colors.muted)
			ui.Text(c, entry.Path).FillWidth().Wrap().TextColor(colors.muted)
			if state.info.Width > 0 && state.info.Height > 0 {
				ui.Textf(c, "%d × %d px", state.info.Width, state.info.Height)
			}
			if state.pending {
				ui.Text(c, thumbnailStatus(c, state)).Wrap().TextColor(colors.muted)
			}
			d.previewProblem(c, state, identity)
		})
	})
}
