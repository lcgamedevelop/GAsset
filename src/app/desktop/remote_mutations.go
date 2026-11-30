package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type remoteItemMutation struct {
	action    library.Action
	entry     remote.Entry
	name      string
	open      bool
	keepBoth  bool
	clipboard remoteFileClipboard
}

type remoteFileClipboard struct {
	view   string
	entry  remote.Entry
	action library.Action
	root   remote.Root
}

func (d *Desktop) canPasteRemoteClipboard(destination remoteBrowser) bool {
	state := &d.remote
	clipboard := state.clipboard
	if clipboard.view == "" || !destination.page.NewFolder {
		return false
	}
	if clipboard.view == remoteViewKey(destination.profile, destination.workspace) {
		return true
	}
	source, ok := state.views[clipboard.view]
	if !ok {
		return false
	}
	from := state.connections[source.profile.ID].client
	to := state.connections[destination.profile.ID].client
	if from == nil || to == nil {
		return false
	}
	if from.Identity().ServerID == to.Identity().ServerID {
		return state.connections[destination.profile.ID].canWorkspaceTransfer &&
			from.Identity().AccountID == to.Identity().AccountID &&
			from.Identity().GrantRevision == to.Identity().GrantRevision &&
			(clipboard.action != library.Move || source.page.NewFolder)
	}
	if !source.transfers.SFTP || !destination.transfers.SFTP ||
		!remoteCanDownload(source, clipboard.entry) || !remoteCanUpload(destination, clipboard.entry.Kind == "directory") {
		return false
	}
	if clipboard.action == library.Move && (!source.transfers.MoveSFTP || clipboard.entry.Kind == "directory" && !source.transfers.HostPolicy) {
		return false
	}
	return true
}

func (d *Desktop) runRemoteItemMutation(view remoteBrowser, mutation remoteItemMutation) {
	state := &d.remote
	connection, connected := state.connections[view.profile.ID]
	key := remoteViewKey(view.profile, view.workspace)
	if !connected || state.busy || state.active != key || !view.page.NewFolder {
		return
	}
	name := strings.TrimSpace(mutation.name)
	if mutation.action == library.Rename && !validRemoteFolderName(name) {
		return
	}
	state.itemMutation.open = false
	if mutation.clipboard.view != "" && mutation.clipboard.view != key {
		if state.clipboard.view == mutation.clipboard.view && state.clipboard.entry == mutation.entry && d.canPasteRemoteClipboard(view) {
			d.runRemoteWorkspaceTransfer(view, mutation)
		}
		return
	}
	d.remoteAction(func(ctx context.Context) func() {
		if !connection.canListTasks {
			taskCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			ctx = taskCtx
			task := d.startRemoteWork(view, tasks.Spec{
				Kind: "file." + string(mutation.action), Target: mutation.entry.Name, Phase: "applying",
			}, cancel)
			defer task.Finish()
		}
		var receipt library.Receipt
		var err error
		expected := mutation.entry.Path
		if mutation.action == library.Undo {
			if view.moveUndo != nil {
				err = connection.client.CallTool(ctx, "gasset.framework.file.workspace_move_undo", remote.Workspace{}, *view.moveUndo, &receipt)
			} else {
				err = connection.client.CallTool(ctx, "file_undo", view.workspace, automation.UndoFileRequest{Token: view.undo}, &receipt)
			}
		} else {
			err = connection.client.CallTool(ctx, "file_action", view.workspace, automation.ActionRequest{
				Action: mutation.action, Name: name, SourceID: mutation.entry.AssetID, SourceRevision: mutation.entry.Revision,
				DestinationRoot: view.root.ID, DestinationFolder: view.directory, KeepBoth: mutation.keepBoth,
			}, &receipt)
			switch mutation.action {
			case library.Rename:
				expected = path.Join(path.Dir(expected), name)
			case library.Copy, library.Move:
				expected = path.Join(view.directory, mutation.entry.Name)
				if mutation.keepBoth {
					expected = ""
				}
			}
		}
		var page remote.Page
		var refreshed bool
		if err == nil {
			page, refreshed = refreshRemoteDirectory(ctx, connection.client, view, expected, mutation.action != library.Delete)
		}
		return func() {
			if state.active != key {
				return
			}
			state.error = err
			current := state.views[key]
			if err == nil {
				current.undo = receipt.UndoToken
				current.moveUndo = nil
				if mutation.action == library.Undo && view.moveUndo != nil && receipt.UndoToken != "" {
					next := *view.moveUndo
					next.OperationID = receipt.UndoToken
					current.moveUndo, current.undo = &next, ""
				}
				if mutation.action == library.Move && state.clipboard.view == key && state.clipboard.entry == mutation.entry {
					state.clipboard = remoteFileClipboard{}
				}
			}
			if refreshed {
				current.page = page
			}
			state.views[key] = current
		}
	})
}

func (d *Desktop) runRemoteWorkspaceTransfer(destination remoteBrowser, mutation remoteItemMutation) {
	state := &d.remote
	source := state.views[mutation.clipboard.view]
	from := state.connections[source.profile.ID].client
	connection := state.connections[destination.profile.ID]
	to := connection.client
	sameHost := from.Identity().ServerID == to.Identity().ServerID
	key := remoteViewKey(destination.profile, destination.workspace)
	d.remoteAction(func(ctx context.Context) func() {
		if !sameHost || !connection.canListTasks {
			taskCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			ctx = taskCtx
			task := d.startRemoteWork(destination, tasks.Spec{
				Kind: "file." + string(mutation.action), Target: mutation.entry.Name, Phase: "applying",
			}, cancel)
			defer task.Finish()
		}
		input := remote.SFTPSource{Client: from, Workspace: source.workspace, Root: mutation.clipboard.root, Entry: mutation.entry}
		output := remote.SFTPDestination{Workspace: destination.workspace, Root: destination.root,
			Directory: destination.directory, KeepBoth: mutation.keepBoth}
		var receipt remote.TransferResult
		var removed library.Receipt
		var err error
		var moveUndo *automation.WorkspaceMoveUndoRequest
		if sameHost {
			sourceDirectory := path.Dir(mutation.entry.Path)
			if sourceDirectory == "." {
				sourceDirectory = ""
			}
			req := automation.WorkspaceTransferRequest{
				Source: automation.WorkspaceFolder{WorkspaceID: source.workspace.ID, Generation: source.workspace.Generation,
					RootID: mutation.clipboard.root.ID, Directory: sourceDirectory},
				Destination: automation.WorkspaceFolder{WorkspaceID: destination.workspace.ID, Generation: destination.workspace.Generation,
					RootID: destination.root.ID, Directory: destination.directory},
				AssetID: mutation.entry.AssetID, Revision: mutation.entry.Revision, Action: mutation.action,
				KeepBoth: mutation.keepBoth, RequestID: rand.Text(),
			}
			var result automation.WorkspaceTransferResult
			err = to.CallTool(ctx, "gasset.framework.file.workspace_transfer", remote.Workspace{}, req, &result)
			receipt.Path, receipt.OperationID, receipt.UndoToken = result.Path, result.OperationID, result.UndoToken
			if result.Native && result.OperationID != "" {
				moveUndo = &automation.WorkspaceMoveUndoRequest{
					Source: req.Source, Destination: req.Destination, OperationID: result.OperationID,
				}
			}
			removed.UndoToken = result.SourceUndo
			if err == nil && result.Problem != "" {
				err = errors.New(result.Problem)
			}
		} else if mutation.action == library.Move {
			receipt, removed, err = to.MoveSFTP(ctx, input, output)
		} else {
			receipt, err = to.CopySFTP(ctx, input, output)
		}
		var page remote.Page
		var refreshed bool
		if receipt.Path != "" {
			page, refreshed = refreshRemoteDirectory(ctx, to, destination, receipt.Path, true)
		}
		return func() {
			if state.active != key {
				return
			}
			state.error = err
			current := state.views[key]
			if receipt.Path != "" {
				current.moveUndo = moveUndo
				if mutation.action == library.Move {
					current.undo = ""
				} else {
					current.undo = receipt.UndoToken
				}
			}
			if removed.UndoToken != "" || moveUndo != nil {
				if original, ok := state.views[mutation.clipboard.view]; ok {
					original.undo, original.moveUndo = removed.UndoToken, nil
					state.views[mutation.clipboard.view] = original
				}
				if state.clipboard.view == mutation.clipboard.view && state.clipboard.entry == mutation.entry {
					state.clipboard = remoteFileClipboard{}
				}
			}
			if refreshed {
				current.page = page
			}
			state.views[key] = current
		}
	})
}

func (d *Desktop) remoteItemMutationDialog(c *ui.Context, view remoteBrowser) {
	mutation := &d.remote.itemMutation
	ui.Modal(c.Key("remote-item-mutation"), &mutation.open, func() {
		ui.Column(c).Width(420).Padding(16).Gap(10).Children(func() {
			title := surfaceLabel(c.Locale(), actionLabelKey(mutation.action))
			copyOrMove := mutation.action == library.Copy || mutation.action == library.Move
			if copyOrMove {
				title = appLabel(c, "file.paste")
			}
			ui.Text(c, title).Bold()
			sourceView, sourceRoot := view, view.root.Name
			if copyOrMove {
				sourceView = d.remote.views[mutation.clipboard.view]
				sourceRoot = mutation.clipboard.root.Name
			}
			ui.Text(c, sourceView.profile.Name+" / "+sourceView.workspace.Name+" / "+path.Join(sourceRoot, mutation.entry.Path)).Wrap()
			if mutation.action == library.Delete {
				ui.Text(c, appLabel(c, "file.delete_hint")).Wrap()
			} else if copyOrMove {
				ui.Text(c, view.profile.Name+" / "+view.workspace.Name+" / "+path.Join(view.root.Name, view.directory)).Wrap()
				ui.Checkbox(c.Key("remote-paste-keep-both"), &mutation.keepBoth, filesLabel(c, "option.keep_both"))
			} else {
				ui.TextInput(c.Key("remote-mutation-name"), &mutation.name).FillWidth().Label(filesLabel(c, "column.name"))
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				ui.Button(c, appLabel(c, "cancel")).OnClick(func() { mutation.open = false })
				ui.PrimaryButton(c, title).
					Disabled(mutation.action == library.Rename && !validRemoteFolderName(strings.TrimSpace(mutation.name))).
					OnClick(func() { d.runRemoteItemMutation(view, *mutation) })
			})
		})
	})
}
