package desktop

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func (d *Desktop) chooseRemoteDownloadComparison(view remoteBrowser, title string) {
	client, ok := d.remoteTransferClient(view)
	if !ok || !view.transfers.Inspect || !view.root.Contains(view.directory) {
		return
	}
	key := remoteViewKey(view.profile, view.workspace)
	d.remoteAction(func(ctx context.Context) func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Directory: true})
		interrupted := ctx.Err() != nil
		return func() {
			if d.remote.active != key || interrupted {
				return
			}
			d.remote.error = err
			if err == nil && len(paths) == 1 {
				batch := &remoteUploadBatch{client: client, view: view, directory: view.directory, localPath: paths[0]}
				d.startRemoteUploadComparison(batch, compareRemoteDownload)
			}
		}
	})
}

func compareRemoteDownload(ctx context.Context, batch *remoteUploadBatch) []remoteUploadItem {
	target, err := library.OpenTransferDestination(batch.localPath)
	if err != nil {
		return []remoteUploadItem{{name: batch.localPath, status: "unknown", err: err}}
	}
	defer target.Close()
	batch.localIdentity, err = target.Identity()
	if err != nil {
		return []remoteUploadItem{{name: batch.localPath, status: "unknown", err: err}}
	}
	batch.localDirectories = make(map[string]string)
	return batch.compareDownloadDirectory(ctx, target, nil, batch.directory, "", 0)
}

func (batch *remoteUploadBatch) compareDownloadDirectory(ctx context.Context, target *library.TransferDestination,
	items []remoteUploadItem, directory, prefix string, depth int) []remoteUploadItem {
	if depth >= 128 {
		return append(items, remoteUploadItem{name: prefix, status: "unknown", err: library.ErrTransferTreeBudget})
	}
	identity, err := target.DirectoryIdentity(prefix)
	if err == nil {
		batch.localDirectories[prefix] = identity
	} else if !errors.Is(err, os.ErrNotExist) {
		return append(items, remoteUploadItem{name: prefix, status: "unknown", err: err})
	}
	remoteNames := make(map[string]bool)
	for offset := 0; ctx.Err() == nil && offset < batch.comparisonLimit(); offset += remote.PageSize {
		page, err := batch.client.Browse(ctx, batch.view.workspace, batch.view.root, directory, "", offset)
		if err == nil {
			err = batch.observeComparisonPage(page)
		}
		if err != nil {
			return append(items, remoteUploadItem{name: directory, status: "unknown", err: err})
		}
		for _, entry := range page.Entries {
			if ctx.Err() != nil || batch.truncated {
				return items
			}
			if len(items) >= batch.comparisonLimit()-1 {
				return batch.reportComparisonLimit(items, prefix)
			}
			relative := path.Join(prefix, entry.Name)
			item := remoteUploadItem{name: relative, directory: prefix, remoteEntry: entry, status: "unknown"}
			remoteNames[entry.Name] = true
			if !library.ValidName(entry.Name) || entry.Path != path.Join(directory, entry.Name) {
				item.err = remote.ErrProtocol
				items = append(items, item)
				continue
			}
			local, err := target.Fingerprint(ctx, relative)
			if err != nil {
				item.err = err
			} else if entry.Kind == "directory" && (!local.Exists || local.Directory) {
				if !local.Exists {
					item.status = "mkdir"
					items = append(items, item)
				}
				items = batch.compareDownloadDirectory(ctx, target, items, entry.Path, relative, depth+1)
				continue
			} else if entry.Kind == "file" && entry.AssetID > 0 {
				item.fingerprint, item.err = batch.client.CompareSFTPTarget(ctx, batch.view.workspace, batch.view.root, directory, entry.Name)
				if item.err == nil && item.fingerprint.Exists && !item.fingerprint.Directory && item.fingerprint.Bytes == entry.Bytes {
					switch {
					case !local.Exists:
						item.status = "new"
					case local == item.fingerprint:
						item.status = "identical"
					default:
						batch.classifyDifference(ctx, &item, local)
					}
				}
			} else if entry.Kind == "directory" {
				item.err = errors.New("a local file occupies this directory path")
			}
			items = append(items, item)
		}
		if !page.HasMore {
			names, err := target.Names(ctx, prefix)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return append(items, remoteUploadItem{name: prefix, status: "unknown", err: err})
			}
			slices.Sort(names)
			for _, name := range names {
				if !remoteNames[name] {
					if len(items) >= batch.comparisonLimit()-1 {
						return batch.reportComparisonLimit(items, prefix)
					}
					items = append(items, remoteUploadItem{name: path.Join(prefix, name), status: "target_only"})
				}
			}
			return items
		}
	}
	return batch.reportComparisonLimit(items, prefix)
}

func (batch *remoteUploadBatch) receiveComparedFiles(ctx context.Context, items []remoteUploadItem, keepBoth bool, progress func(int)) {
	target, targetErr := library.OpenTransferDestination(batch.localPath)
	if targetErr == nil {
		defer target.Close()
		var identity os.FileInfo
		identity, targetErr = target.Identity()
		if targetErr == nil && (batch.localIdentity == nil || !os.SameFile(batch.localIdentity, identity)) {
			targetErr = errors.New("the selected download directory changed after comparison")
		}
	}
	blocked := make(map[string]bool)
	for index := range items {
		item := &items[index]
		if item.status != "mkdir" {
			continue
		}
		if ctx.Err() != nil {
			item.status = "cancelled"
			continue
		}
		item.err = downloadDirectoryError(blocked, item.directory, targetErr)
		if item.err == nil {
			var identity string
			identity, item.err = target.CreateDirectory(ctx, item.name, batch.localDirectories[item.directory])
			if item.err == nil {
				batch.localDirectories[item.name] = identity
			}
		}
		item.status = "committed"
		if item.err != nil {
			item.status = "failed"
			blocked[item.name] = true
		}
		progress(1)
	}
	for index := range items {
		item := &items[index]
		if !item.transfers(keepBoth) {
			continue
		}
		if item.err = downloadDirectoryError(blocked, item.directory, targetErr); item.err != nil {
			item.status = "failed"
			progress(1)
		}
	}
	if batch.view.transfers.DownloadBatch {
		batch.receiveSmallFiles(ctx, target, items, progress)
	}
	for index := range items {
		item := &items[index]
		if !item.transfers(keepBoth) {
			continue
		}
		if ctx.Err() != nil {
			item.status = "cancelled"
			continue
		}
		if item.err == nil {
			item.receipt, item.err = batch.client.DownloadComparedSFTPFile(ctx, batch.view.workspace, batch.view.root,
				item.remoteEntry, item.fingerprint, target, item.name, batch.localDirectories[item.directory], item.targetDigest, item.status == "conflict")
		}
		item.status = "committed"
		if item.receipt.Path == "" {
			item.status = "failed"
		}
		progress(1)
	}
}

func downloadDirectoryError(blocked map[string]bool, directory string, targetErr error) error {
	for parent := directory; parent != "" && parent != "."; parent = path.Dir(parent) {
		if blocked[parent] {
			return errors.New("the planned local directory could not be created")
		}
	}
	return targetErr
}

func (batch *remoteUploadBatch) receiveSmallFiles(ctx context.Context, target *library.TransferDestination, items []remoteUploadItem, progress func(int)) {
	policy, _ := library.ActiveTransferPolicy(ctx)
	for _, group := range smallFileGroups(items, batch.view.transfers.DirectoryIdentity, policy) {
		if ctx.Err() != nil {
			break
		}
		remoteDirectory := batch.directory
		if group.directory != "" {
			remoteDirectory = path.Join(remoteDirectory, group.directory)
		}
		requests := make([]remote.SFTPDownloadBatchItem, 0, len(group.indices))
		for _, index := range group.indices {
			item := items[index]
			requests = append(requests, remote.SFTPDownloadBatchItem{Entry: item.remoteEntry, Fingerprint: item.fingerprint,
				Destination: item.name, DirectoryIdentity: batch.localDirectories[item.directory], TargetDigest: item.targetDigest})
		}
		results, err := batch.client.DownloadSmallSFTPBatch(ctx, batch.view.workspace, batch.view.root, remoteDirectory, target, requests)
		for _, index := range group.indices {
			item := &items[index]
			result := results[item.name]
			item.receipt, item.err = result.TransferResult, err
			item.status = "failed"
			if result.Path != "" {
				item.status = "committed"
				item.err = nil
			}
			if result.Problem != "" {
				item.err = errors.New(result.Problem)
			}
		}
		progress(len(group.indices))
	}
}
