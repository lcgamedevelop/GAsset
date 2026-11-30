package desktop

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type remoteTransferState struct {
	view      string
	confirm   bool
	running   bool
	keepBoth  bool
	source    library.ImportSource
	root      remote.Root
	directory string
	name      string
	completed int64
	total     int64
	receipt   remote.TransferResult
}

func (d *Desktop) remoteTransferClient(view remoteBrowser) (*remote.Client, bool) {
	state := &d.remote
	connection, ok := state.connections[view.profile.ID]
	return connection.client, ok && remoteViewKey(view.profile, view.workspace) == state.active &&
		!d.closing && !state.busy && !state.transfer.confirm
}

func remoteCanUpload(view remoteBrowser, folder bool) bool {
	if folder {
		return view.transfers.UploadTree
	}
	return view.transfers.Upload
}

func remoteCanDownload(view remoteBrowser, source remote.Entry) bool {
	if source.Kind == "directory" {
		return view.transfers.DownloadTree
	}
	return source.Kind == "file" && view.transfers.Download
}

func (d *Desktop) chooseRemoteUpload(view remoteBrowser, directory, title string, folder bool) {
	if _, ok := d.remoteTransferClient(view); !ok || !remoteCanUpload(view, folder) || !view.root.Contains(directory) {
		return
	}
	d.remoteAction(func(ctx context.Context) func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Directory: folder})
		canceled := ctx.Err() != nil
		return func() {
			if err != nil {
				d.remote.error = err
			} else if !canceled && len(paths) != 0 {
				d.prepareRemoteUpload(view, directory, paths)
			}
		}
	})
}

func (d *Desktop) remoteUploadDrop(c *ui.Context, element ui.Element, view remoteBrowser, directory string) {
	if !view.transfers.Upload && !view.transfers.UploadTree || d.remote.busy || d.remote.transfer.confirm ||
		!view.root.Contains(directory) {
		return
	}
	if element.FileDragOver() {
		element.Background(paletteColors(c).selected)
	}
	if paths := element.DroppedFiles(); len(paths) != 0 {
		paths := slices.Clone(paths)
		d.window.Update(func() { d.prepareRemoteUpload(view, directory, paths) })
	}
}

func (d *Desktop) prepareRemoteUpload(view remoteBrowser, directory string, paths []string) {
	client, ok := d.remoteTransferClient(view)
	if !ok || !view.root.Contains(directory) {
		return
	}
	if view.transfers.Compare {
		d.prepareRemoteUploadBatch(client, view, directory, paths)
		return
	}
	if len(paths) != 1 {
		d.remote.error = errors.New("select one file or folder to upload")
		return
	}
	d.remoteAction(func(ctx context.Context) func() {
		source, err := library.CaptureImportSource(paths[0])
		if err == nil && !remoteCanUpload(view, source.IsDirectory()) {
			err = errors.New("the server does not accept this kind of upload")
		}
		if err == nil {
			err = ctx.Err()
		}
		return func() {
			if remoteViewKey(view.profile, view.workspace) != d.remote.active {
				return
			}
			d.remote.error = err
			if err == nil {
				d.remote.transfer = remoteTransferState{view: d.remote.active, confirm: true,
					source: source, root: view.root, directory: directory, name: source.Name()}
			}
		}
	})
}

func (d *Desktop) commitRemoteUpload(view remoteBrowser) {
	state := &d.remote
	prepared := state.transfer
	state.transfer.confirm = false
	client, ok := d.remoteTransferClient(view)
	if !ok || !prepared.confirm || prepared.view != state.active || !remoteCanUpload(view, prepared.source.IsDirectory()) {
		return
	}
	d.runRemoteTransfer(view, "transfer.upload", prepared.name, func(ctx context.Context, progress func(int64, int64)) (remote.TransferResult, error) {
		upload := client.Upload
		if view.transfers.SFTP {
			upload = client.UploadSFTP
		}
		return upload(ctx, view.workspace, prepared.root, prepared.directory, prepared.source, prepared.keepBoth, progress)
	}, true)
}

func (d *Desktop) chooseRemoteDownload(view remoteBrowser, source remote.Entry, title string) {
	client, ok := d.remoteTransferClient(view)
	if !ok || !remoteCanDownload(view, source) || !view.root.Contains(source.Path) {
		return
	}
	d.remoteAction(func(ctx context.Context) func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Directory: true})
		canceled := ctx.Err() != nil
		return func() {
			if err != nil {
				d.remote.error = err
				return
			}
			if canceled || len(paths) != 1 || remoteViewKey(view.profile, view.workspace) != d.remote.active {
				return
			}
			d.runRemoteTransfer(view, "transfer.download", source.Name, func(ctx context.Context, progress func(int64, int64)) (remote.TransferResult, error) {
				destination := filepath.Join(paths[0], source.Name)
				download := client.Download
				if view.transfers.SFTP {
					download = client.DownloadSFTP
				}
				return download(ctx, view.workspace, view.root, source, destination, progress)
			}, false)
		}
	})
}

func (d *Desktop) runRemoteTransfer(view remoteBrowser, kind, name string,
	transfer func(context.Context, func(int64, int64)) (remote.TransferResult, error), refresh bool) {
	state := &d.remote
	client, ok := d.remoteTransferClient(view)
	if !ok {
		return
	}
	viewKey, request := state.active, state.request+1
	state.transfer = remoteTransferState{view: viewKey, running: true, name: name}
	d.remoteAction(func(ctx context.Context) func() {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		spec := tasks.Spec{Kind: kind, Target: name, Phase: "transferring", Unit: "bytes"}
		if view.transfers.Resumable {
			spec.Control = "pause"
		}
		live := d.startRemoteWork(view, spec, cancel)
		defer live.Finish()
		var last time.Time
		progress := func(completed, total int64) {
			now := time.Now()
			if completed != total && now.Sub(last) < 150*time.Millisecond {
				return
			}
			last = now
			live.Update("transferring", completed, total)
			d.window.Update(func() {
				if state.request == request && state.active == viewKey && state.transfer.running {
					state.transfer.completed, state.transfer.total = completed, total
				}
			})
		}
		result, err := transfer(ctx, progress)
		recoverable, _ := client.RecoverableTransfers()
		var page remote.Page
		var refreshed bool
		if refresh && result.Path != "" && ctx.Err() == nil {
			page, refreshed = refreshRemoteDirectory(ctx, client, view, result.Path, true)
		}
		return func() {
			d.setRemoteRecoverable(view.profile.ID, client, recoverable)
			if state.active != viewKey {
				return
			}
			state.transfer.running = false
			state.transfer.receipt, state.error = result, err
			if refreshed {
				current := state.views[viewKey]
				current.page = page
				state.views[viewKey] = current
			}
		}
	})
}

func refreshRemoteDirectory(ctx context.Context, client *remote.Client, view remoteBrowser, relative string, wantPresent bool) (remote.Page, bool) {
	directory := path.Dir(relative)
	if directory == "." {
		directory = ""
	}
	mayShow := relative != "" && directory == view.directory && view.applied == "" && view.offset == 0 && len(view.extensions) == 0
	refresh, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	var previous remote.Page
	read := false
	for {
		page, err := client.BrowseSorted(refresh, view.workspace, view.root, view.directory, view.applied, view.offset,
			view.sort.Normalized(), view.extensions...)
		if err != nil {
			return previous, read
		}
		previous, read = page, true
		hasEntry := slices.ContainsFunc(page.Entries, func(entry remote.Entry) bool {
			return entry.Path == relative
		})
		if !mayShow || page.HasMore || hasEntry == wantPresent {
			return page, true
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-refresh.Done():
			timer.Stop()
			return previous, true
		case <-timer.C:
		}
	}
}

func (d *Desktop) remoteTransferFeedback(c *ui.Context, view remoteBrowser) {
	state := &d.remote.transfer
	if state.view != d.remote.active {
		return
	}
	if state.receipt.Name != "" {
		ui.Text(c, appLabel(c, "remote.transfer.completed")+" · "+state.receipt.Name+" · "+
			byteSize(state.receipt.Bytes)).SingleLine().TextColor(c.Theme().TextMuted)
	}
	ui.Modal(c.Key("remote-upload-confirm"), &state.confirm, func() {
		ui.Column(c).Width(475).Padding(20).Gap(10).Children(func() {
			label := "remote.transfer.upload"
			if state.source.IsDirectory() {
				label = "remote.transfer.upload_folder"
			}
			ui.Text(c, appLabel(c, label)).Bold()
			ui.Text(c, state.name).Wrap()
			destination := view.profile.Name + " / " + view.workspace.Name + " / " + state.root.Name
			if state.directory != "" {
				destination += "/" + state.directory
			}
			ui.Text(c, destination).Wrap().TextColor(c.Theme().TextMuted)
			ui.Checkbox(c.Key("remote-upload-keep-both"), &state.keepBoth, filesLabel(c, "option.keep_both"))
			ui.Row(c).Gap(8).Children(func() {
				ui.Spacer(c)
				ui.Button(c, appLabel(c, "cancel")).OnClick(func() { state.confirm = false })
				ui.PrimaryButton(c.Key("remote-upload-commit"), appLabel(c, "remote.transfer.confirm")).
					OnClick(func() { d.commitRemoteUpload(view) })
			})
		})
	})
}

func (d *Desktop) remoteUploadControl(c *ui.Context, view remoteBrowser) {
	state := &d.remote
	if view.root.ID == "" || !view.transfers.Upload && !view.transfers.UploadTree {
		return
	}
	disabled := state.busy || state.transfer.confirm
	if view.transfers.Upload && view.transfers.UploadTree {
		shellRow(c.Key("remote-upload"), appLabel(c, "remote.transfer.choose_upload"), nil, false).Disabled(disabled).
			PopoverMenuButton(func(menu *ui.Menu) {
				for _, choice := range []struct {
					label  string
					folder bool
				}{{"remote.transfer.upload", false}, {"remote.transfer.upload_folder", true}} {
					title := appLabel(c, choice.label)
					if menu.Item(title).ID(choice.label).Chosen() {
						d.window.Update(func() { d.chooseRemoteUpload(view, view.directory, title, choice.folder) })
					}
				}
				if view.transfers.Compare {
					title := appLabel(c, "remote.batch.compare_local_folder")
					if menu.Item(title).ID("remote-compare-local-folder").Chosen() {
						d.window.Update(func() { d.chooseRemoteFolderComparison(view, title) })
					}
				}
			})
		return
	}
	folder, label := view.transfers.UploadTree, "remote.transfer.upload"
	if folder {
		label = "remote.transfer.upload_folder"
	}
	title := appLabel(c, label)
	shellRow(c.Key("remote-upload"), title, nil, false).Disabled(disabled).
		OnClick(func() { d.chooseRemoteUpload(view, view.directory, title, folder) })
}
