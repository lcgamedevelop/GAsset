package desktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type remoteUploadItem struct {
	name         string
	directory    string
	source       library.ImportSource
	fingerprint  library.TransferFingerprint
	treeProofs   map[string]string
	targetDigest string
	status       string
	err          error
	receipt      remote.TransferResult
	remoteEntry  remote.Entry
}

type remoteUploadBatch struct {
	client            *remote.Client
	view              remoteBrowser
	directory         string
	items             []remoteUploadItem
	cancel            context.CancelFunc
	comparing         bool
	confirm           bool
	running           bool
	complete          bool
	keepBoth          bool
	admitted          int
	finished          int
	list              ui.ListState
	localPath         string
	localSourcePath   string
	localIdentity     os.FileInfo
	folderComparison  bool
	catalogRevision   int64
	baseline          *library.SyncBaseline
	remoteDirectories map[string]string
	localDirectories  map[string]string
	truncated         bool
	treeProofCount    int
	policy            library.TransferPolicy
	policyPinned      bool
}

const maxRemoteDropItems = 256

func (d *Desktop) prepareRemoteUploadBatch(client *remote.Client, view remoteBrowser, directory string, paths []string) {
	if len(paths) > maxRemoteDropItems {
		d.remote.error = fmt.Errorf("select at most %d files or folders per upload", maxRemoteDropItems)
		return
	}
	d.startRemoteUploadComparison(&remoteUploadBatch{client: client, view: view, directory: directory}, func(ctx context.Context, batch *remoteUploadBatch) []remoteUploadItem {
		return compareRemoteUpload(ctx, batch, paths)
	})
}

func (d *Desktop) chooseRemoteFolderComparison(view remoteBrowser, title string) {
	client, ok := d.remoteTransferClient(view)
	if !ok || !view.transfers.Compare || !view.root.Contains(view.directory) {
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
			if err != nil || len(paths) != 1 {
				return
			}
			d.startRemoteUploadComparison(&remoteUploadBatch{client: client, view: view, directory: view.directory,
				folderComparison: true, localSourcePath: paths[0]}, func(ctx context.Context, batch *remoteUploadBatch) []remoteUploadItem {
				source, err := library.CaptureImportSource(paths[0])
				if err != nil {
					return []remoteUploadItem{{name: filepath.Base(paths[0]), status: "unknown", err: err}}
				}
				children, err := source.TransferChildren(ctx)
				if err != nil {
					return []remoteUploadItem{{name: source.Name(), status: "unknown", err: err}}
				}
				var items []remoteUploadItem
				for _, child := range children {
					if ctx.Err() != nil || batch.truncated {
						break
					}
					items = compareRemoteUploadItem(ctx, batch, items, remoteUploadItem{
						name: child.Name(), source: child, directory: batch.directory, status: "unknown",
					}, false)
				}
				return batch.appendRemoteTargetOnly(ctx, items, batch.directory, "", children)
			})
		}
	})
}

func (d *Desktop) startRemoteUploadComparison(batch *remoteUploadBatch,
	compare func(context.Context, *remoteUploadBatch) []remoteUploadItem) {
	key := remoteViewKey(batch.view.profile, batch.view.workspace)
	previous := d.remote.uploads[key]
	if previous != nil && !previous.complete {
		return
	}
	ctx, cancel := context.WithCancel(d.context)
	batch.cancel, batch.comparing = cancel, true
	if d.remote.uploads == nil {
		d.remote.uploads = make(map[string]*remoteUploadBatch)
	}
	d.remote.uploads[key] = batch
	session := d.session
	live := d.startRemoteWork(batch.view, tasks.Spec{Kind: "transfer.compare", Target: batch.directory, Phase: "comparing"}, cancel)
	go func() {
		defer live.Finish()
		run, err := batch.client.TransferContext(ctx, batch.view.workspace)
		batch.policy, batch.policyPinned = library.ActiveTransferPolicy(run)
		var items []remoteUploadItem
		if err == nil {
			batch.openBaseline(run, session)
			items = compare(run, batch)
		} else {
			items = []remoteUploadItem{{name: batch.directory, status: "unknown", err: err}}
		}
		interrupted := ctx.Err() != nil
		if !interrupted {
			batch.rememberBaseline(ctx, items)
		}
		d.window.Update(func() {
			defer cancel()
			if d.closing || d.remote.uploads[key] != batch {
				return
			}
			if interrupted || ctx.Err() != nil {
				if previous != nil {
					d.remote.uploads[key] = previous
				} else {
					delete(d.remote.uploads, key)
				}
				return
			}
			batch.items, batch.comparing, batch.confirm, batch.cancel = items, false, true, nil
		})
	}()
}

func compareRemoteUpload(ctx context.Context, batch *remoteUploadBatch, paths []string) []remoteUploadItem {
	counts := make(map[string]int)
	for _, path := range paths {
		counts[filepath.Base(filepath.Clean(path))]++
	}
	items := make([]remoteUploadItem, 0, len(paths))
	for _, local := range paths {
		if ctx.Err() != nil || batch.truncated {
			break
		}
		name := filepath.Base(filepath.Clean(local))
		item := remoteUploadItem{name: name, directory: batch.directory, status: "unknown"}
		if counts[name] > 1 {
			item.status = "duplicate"
			items = append(items, item)
			continue
		}
		item.source, item.err = library.CaptureImportSource(local)
		items = compareRemoteUploadItem(ctx, batch, items, item, false)
	}
	return items
}

func compareRemoteUploadItem(ctx context.Context, batch *remoteUploadBatch, items []remoteUploadItem, item remoteUploadItem, parentMissing bool) []remoteUploadItem {
	if batch.truncated || len(items) >= batch.comparisonLimit()-1 {
		return batch.reportComparisonLimit(items, item.directory)
	}
	if item.err != nil || !remoteCanUpload(batch.view, item.source.IsDirectory()) {
		return append(items, item)
	}
	if !parentMissing {
		item.err = batch.pinRemoteDirectory(ctx, item.directory)
		if item.err != nil {
			return append(items, item)
		}
	}
	if item.source.IsDirectory() {
		fits, err := item.source.FitsTransferArchive(ctx)
		item.err = err
		if err == nil && !fits {
			item.err = library.ErrTransferTreeBudget
		}
	}
	if item.err == nil {
		if item.source.IsDirectory() && batch.baseline != nil {
			item.fingerprint, item.err = item.source.FingerprintTransferTree(ctx, func(relative, digest string) {
				if batch.treeProofCount+len(item.treeProofs) >= batch.comparisonLimit() {
					return
				}
				if item.treeProofs == nil {
					item.treeProofs = make(map[string]string)
				}
				item.treeProofs[relative] = digest
			})
		} else {
			item.fingerprint, item.err = item.source.FingerprintTransfer(ctx, nil)
		}
	}
	if item.source.IsDirectory() && errors.Is(item.err, library.ErrTransferTreeBudget) {
		var target library.TransferFingerprint
		if !parentMissing {
			target, item.err = batch.client.InspectSFTPTargetKind(ctx, batch.view.workspace, batch.view.root, item.directory, item.source.Name())
			if item.err != nil {
				return append(items, item)
			}
		}
		if target.Exists && !target.Directory {
			item.err = errors.New("a file occupies the location of this oversized directory")
			return append(items, item)
		}
		item.err = nil
		return expandRemoteDirectory(ctx, batch, items, item, !target.Exists)
	}
	if item.err != nil {
		return append(items, item)
	}
	if parentMissing {
		item.status = "new"
		batch.treeProofCount += len(item.treeProofs)
		return append(items, item)
	}
	target, err := batch.client.CompareSFTPTarget(ctx, batch.view.workspace, batch.view.root, item.directory, item.source.Name())
	if err != nil {
		if item.source.IsDirectory() {
			if kind, kindErr := batch.client.InspectSFTPTargetKind(ctx, batch.view.workspace, batch.view.root, item.directory, item.source.Name()); kindErr == nil && kind.Directory {
				return expandRemoteDirectory(ctx, batch, items, item, false)
			}
		}
		item.err = err
		return append(items, item)
	}
	switch {
	case !target.Exists:
		item.status = "new"
	case target == item.fingerprint:
		item.status = "identical"
	case target.Directory && item.fingerprint.Directory:
		return expandRemoteDirectory(ctx, batch, items, item, false)
	default:
		batch.classifyDifference(ctx, &item, target)
	}
	batch.treeProofCount += len(item.treeProofs)
	return append(items, item)
}

func expandRemoteDirectory(ctx context.Context, batch *remoteUploadBatch, items []remoteUploadItem, item remoteUploadItem, missing bool) []remoteUploadItem {
	children, err := item.source.TransferChildren(ctx)
	if err != nil {
		item.err = err
		return append(items, item)
	}
	directory := path.Join(item.directory, item.source.Name())
	if missing {
		item.status = "mkdir"
		items = append(items, item)
	}
	for _, child := range children {
		if ctx.Err() != nil || batch.truncated {
			break
		}
		items = compareRemoteUploadItem(ctx, batch, items, remoteUploadItem{
			name: path.Join(item.name, child.Name()), directory: directory, source: child, status: "unknown",
		}, missing)
	}
	if batch.folderComparison && !missing {
		return batch.appendRemoteTargetOnly(ctx, items, directory, item.name, children)
	}
	return items
}

func (batch *remoteUploadBatch) appendRemoteTargetOnly(ctx context.Context, items []remoteUploadItem, directory, prefix string, local []library.ImportSource) []remoteUploadItem {
	if batch.truncated {
		return items
	}
	names := make(map[string]bool, len(local))
	for _, item := range local {
		names[item.Name()] = true
	}
	for offset := 0; ctx.Err() == nil && offset < batch.comparisonLimit(); offset += remote.PageSize {
		page, err := batch.client.Browse(ctx, batch.view.workspace, batch.view.root, directory, "", offset)
		if err == nil {
			err = batch.observeComparisonPage(page)
		}
		if err != nil {
			return append(items, remoteUploadItem{name: directory, status: "unknown", err: err})
		}
		for _, item := range page.Entries {
			if !names[item.Name] && item.Path == path.Join(directory, item.Name) {
				if len(items) >= batch.comparisonLimit()-1 {
					return batch.reportComparisonLimit(items, directory)
				}
				items = append(items, remoteUploadItem{name: path.Join(prefix, item.Name), status: "target_only"})
			}
		}
		if !page.HasMore {
			return items
		}
	}
	return batch.reportComparisonLimit(items, directory)
}

func (batch *remoteUploadBatch) reportComparisonLimit(items []remoteUploadItem, directory string) []remoteUploadItem {
	if !batch.truncated {
		batch.truncated = true
		items = append(items, remoteUploadItem{name: directory, status: "unknown", err: errors.New("the folder comparison exceeded its entry limit")})
	}
	return items
}

func (batch *remoteUploadBatch) comparisonLimit() int {
	if batch.policy.ComparisonMaxEntries == 0 {
		return library.TransferTreeMaxEntries
	}
	return min(batch.policy.ComparisonMaxEntries, library.TransferTreeMaxEntries)
}

func (batch *remoteUploadBatch) pinRemoteDirectory(ctx context.Context, directory string) error {
	if !batch.view.transfers.DirectoryIdentity || batch.remoteDirectories[directory] != "" {
		return nil
	}
	identity, err := batch.client.SFTPDirectoryIdentity(ctx, batch.view.workspace, batch.view.root, directory)
	if err != nil {
		return err
	}
	if batch.remoteDirectories == nil {
		batch.remoteDirectories = make(map[string]string)
	}
	batch.remoteDirectories[directory] = identity
	return nil
}

func (batch *remoteUploadBatch) observeComparisonPage(page remote.Page) error {
	if !page.Complete {
		return errors.New("the remote directory does not have a complete listing")
	}
	if page.Revision != 0 {
		if batch.catalogRevision != 0 && batch.catalogRevision != page.Revision {
			return errors.New("the remote directory changed during comparison")
		}
		batch.catalogRevision = page.Revision
	}
	return nil
}

func (d *Desktop) runRemoteUploadBatch(key string, batch *remoteUploadBatch) {
	if d.closing || d.remote.uploads[key] != batch || !batch.confirm {
		return
	}
	ctx, cancel := context.WithCancel(d.context)
	if batch.policyPinned {
		ctx = library.WithTransferPolicy(ctx, batch.policy)
	}
	batch.confirm, batch.running, batch.cancel = false, true, cancel
	items := make([]remoteUploadItem, len(batch.items))
	copy(items, batch.items)
	keepBoth := batch.keepBoth
	for _, item := range items {
		if item.status == "mkdir" || item.transfers(keepBoth) {
			batch.admitted++
		}
	}
	kind := "transfer.upload"
	if batch.localPath != "" {
		kind = "transfer.download"
	}
	total := int64(batch.admitted)
	live := d.startRemoteWork(batch.view, tasks.Spec{Kind: kind, Target: batch.directory, Phase: "transferring", Unit: "items"}, cancel)
	live.Update("transferring", 0, total)
	go func() {
		defer cancel()
		defer live.Finish()
		var completed int64
		progress := func(count int) {
			completed += int64(count)
			live.Update("transferring", completed, total)
			d.window.Update(func() {
				if d.remote.uploads[key] == batch {
					batch.finished += count
				}
			})
		}
		if batch.localPath != "" {
			batch.receiveComparedFiles(ctx, items, keepBoth, progress)
		} else {
			batch.createSplitDirectories(ctx, items, progress)
			grouped := batch.sendSmallFiles(ctx, items, progress)
			for index := range items {
				item := &items[index]
				if grouped[index] {
					continue
				}
				if !item.transfers(keepBoth) {
					continue
				}
				if ctx.Err() != nil {
					item.status = "cancelled"
					continue
				}
				item.receipt, item.err = batch.client.UploadComparedSFTP(ctx, batch.view.workspace, batch.view.root, item.directory,
					item.source, item.fingerprint, batch.remoteDirectories[item.directory], item.targetDigest, item.status == "conflict", nil)
				if item.receipt.Path != "" {
					item.status = "committed"
				} else {
					item.status = "failed"
				}
				progress(1)
			}
		}
		batch.rememberBaseline(context.WithoutCancel(ctx), items)
		recoverable, _ := batch.client.RecoverableTransfers()
		d.window.Update(func() {
			d.setRemoteRecoverable(batch.view.profile.ID, batch.client, recoverable)
			if d.closing || d.remote.uploads[key] != batch {
				return
			}
			batch.items, batch.running, batch.complete, batch.cancel = items, false, true, nil
			current, ok := d.remote.views[key]
			if batch.localPath == "" && ok && d.remote.active == key && current.root.ID == batch.view.root.ID && current.directory == batch.directory {
				d.remoteBrowse(current, current.root, current.directory, current.applied, 0)
			}
		})
	}()
}

func (item remoteUploadItem) transfers(keepBoth bool) bool {
	return item.status == "new" || item.status == "updated" || item.status == "conflict" && keepBoth
}

func (batch *remoteUploadBatch) openBaseline(ctx context.Context, session *library.Session) {
	local, direction := batch.localSourcePath, "upload"
	if batch.localPath != "" {
		local, direction = batch.localPath, "download"
	}
	if local == "" || session == nil || !batch.view.transfers.DirectoryIdentity {
		return
	}
	if err := batch.pinRemoteDirectory(ctx, batch.directory); err != nil {
		return
	}
	directory, err := library.OpenTransferDestination(local)
	if err != nil {
		return
	}
	defer directory.Close()
	localID, err := directory.StableIdentity()
	if err != nil {
		return
	}
	server := batch.client.Identity()
	batch.baseline = library.NewSyncBaseline(session, direction, local, localID, server.ServerID, server.AccountID, server.GrantRevision,
		batch.view.workspace.ID, batch.view.root.ID, batch.directory, batch.remoteDirectories[batch.directory])
}

func (batch *remoteUploadBatch) classifyDifference(ctx context.Context, item *remoteUploadItem, destination library.TransferFingerprint) {
	item.status = "conflict"
	if !item.fingerprint.Directory && !destination.Directory && destination.SHA256 != "" {
		if digest, err := batch.baseline.Lookup(ctx, item.name); err == nil && digest == destination.SHA256 {
			item.status, item.targetDigest = "updated", digest
		}
	}
}

func (batch *remoteUploadBatch) rememberBaseline(ctx context.Context, items []remoteUploadItem) {
	if batch.baseline == nil {
		return
	}
	verified := make(map[string]string)
	for _, item := range items {
		if item.status != "identical" && !(item.status == "committed" && item.receipt.Name == path.Base(item.name)) {
			continue
		}
		if item.fingerprint.Directory {
			for name, digest := range item.treeProofs {
				verified[path.Join(item.name, name)] = digest
			}
		} else if item.fingerprint.SHA256 != "" {
			verified[item.name] = item.fingerprint.SHA256
		}
	}
	_ = batch.baseline.Record(ctx, verified)
}

func (batch *remoteUploadBatch) createSplitDirectories(ctx context.Context, items []remoteUploadItem, progress func(int)) {
	blocked := make(map[string]bool)
	for index := range items {
		item := &items[index]
		if item.status != "mkdir" && !item.transfers(batch.keepBoth) {
			continue
		}
		for parent := item.directory; parent != "" && parent != "."; parent = path.Dir(parent) {
			if blocked[parent] {
				item.status, item.err = "failed", errors.New("the planned destination directory could not be created")
				progress(1)
				break
			}
		}
		if item.status != "mkdir" {
			continue
		}
		name := item.source.Name()
		if ctx.Err() != nil {
			item.status = "cancelled"
			blocked[path.Join(item.directory, name)] = true
			continue
		}
		var receipt library.Receipt
		_, item.err = item.source.TransferChildren(ctx)
		if item.err == nil {
			item.err = batch.client.CallTool(ctx, "file_action", batch.view.workspace, automation.ActionRequest{
				Action: library.NewFolder, DestinationRoot: batch.view.root.ID, DestinationFolder: item.directory, Name: name,
				DirectoryIdentity: batch.remoteDirectories[item.directory],
			}, &receipt)
		}
		if item.err == nil && batch.view.transfers.DirectoryIdentity && receipt.DirectoryIdentity == "" {
			item.err = remote.ErrProtocol
		}
		if item.err != nil {
			item.status = "failed"
			blocked[path.Join(item.directory, name)] = true
		} else {
			if batch.view.transfers.DirectoryIdentity {
				batch.remoteDirectories[path.Join(item.directory, name)] = receipt.DirectoryIdentity
			}
			item.status = "committed"
			item.receipt = remote.TransferResult{Name: name, Path: path.Join(item.directory, name),
				OperationID: receipt.OperationID, UndoToken: receipt.UndoToken}
		}
		progress(1)
	}
}

func (batch *remoteUploadBatch) sendSmallFiles(ctx context.Context, items []remoteUploadItem, progress func(int)) map[int]bool {
	combine := batch.view.transfers.DirectoryIdentity
	sent := make(map[int]bool)
	policy, _ := library.ActiveTransferPolicy(ctx)
	for _, group := range smallFileGroups(items, combine, policy) {
		if ctx.Err() != nil {
			break
		}
		directory := group.directory
		if combine {
			directory = batch.directory
		}
		sources := make([]remote.SFTPBatchItem, 0, len(group.indices))
		for _, index := range group.indices {
			item := items[index]
			source := remote.SFTPBatchItem{Source: item.source, Fingerprint: item.fingerprint}
			if combine {
				source.Relative, source.DirectoryIdentity = item.name, batch.remoteDirectories[item.directory]
				source.TargetDigest = item.targetDigest
			}
			sources = append(sources, source)
		}
		results, err := batch.client.UploadSmallSFTPBatch(ctx, batch.view.workspace, batch.view.root, directory, batch.remoteDirectories[directory], sources)
		for _, index := range group.indices {
			item := &items[index]
			key := item.source.Name()
			if combine {
				key = item.name
			}
			result := results[key]
			item.receipt, item.err = result.TransferResult, err
			item.status = "failed"
			if result.Path != "" {
				item.status = "committed"
			}
			if result.Problem != "" {
				item.err = errors.New(result.Problem)
			}
			sent[index] = true
		}
		progress(len(group.indices))
	}
	return sent
}

type smallFileGroup struct {
	directory string
	indices   []int
}

func smallFileGroups(items []remoteUploadItem, combine bool, policy library.TransferPolicy) []smallFileGroup {
	byDirectory := make(map[string][]int)
	for index, item := range items {
		if item.status != "new" && !(combine && item.status == "updated") ||
			item.fingerprint.Directory || item.fingerprint.Bytes > policy.SmallFileMaxBytes {
			continue
		}
		directory := item.directory
		if combine {
			directory = ""
		}
		byDirectory[directory] = append(byDirectory[directory], index)
	}
	var groups []smallFileGroup
	for _, directory := range slices.Sorted(maps.Keys(byDirectory)) {
		indices := byDirectory[directory]
		for len(indices) >= policy.SmallBatchMinFiles {
			count := min(policy.SmallBatchMaxFiles, len(indices))
			if rest := len(indices) - count; rest > 0 && rest < policy.SmallBatchMinFiles && len(indices) >= 2*policy.SmallBatchMinFiles {
				count = len(indices) - policy.SmallBatchMinFiles
			}
			var pathBytes, accepted int
			remaining := policy.BatchArchiveLimit() - 1024
			for _, index := range indices[:count] {
				name := items[index].name
				if !combine {
					name = path.Base(name)
				}
				pathBytes += len(name)
				remaining -= 4096 + (items[index].fingerprint.Bytes+511)/512*512
				if pathBytes > library.TransferSmallBatchPathBytes || remaining < 0 {
					break
				}
				accepted++
			}
			if accepted >= policy.SmallBatchMinFiles {
				groups = append(groups, smallFileGroup{directory, indices[:accepted]})
			}
			indices = indices[max(accepted, 1):]
		}
	}
	return groups
}

func (d *Desktop) dismissRemoteUploadBatch(key string) {
	if batch := d.remote.uploads[key]; batch != nil {
		if batch.cancel != nil {
			batch.cancel()
		}
		delete(d.remote.uploads, key)
	}
}

func (d *Desktop) remoteUploadBatchFeedback(c *ui.Context) {
	key := d.remote.active
	batch := d.remote.uploads[key]
	if batch == nil {
		return
	}
	labels := func(name string) string { return appLabel(c, "remote.batch."+name) }
	if batch.comparing || batch.running {
		title := labels("comparing")
		if batch.localPath != "" {
			title = labels("comparing_download")
		}
		if batch.running {
			progress := labels("progress")
			if batch.localPath != "" {
				progress = labels("download_progress")
			}
			title = fmt.Sprintf(progress, batch.finished, batch.admitted)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).Grow(1)
			ui.Button(c, appLabel(c, "cancel")).OnClick(func() {
				if batch.comparing {
					d.dismissRemoteUploadBatch(key)
				} else if batch.cancel != nil {
					batch.cancel()
				}
			})
		})
		return
	}
	show := &batch.confirm
	if batch.complete {
		show = &batch.complete
	}
	ui.Modal(c.Key("remote-upload-batch"), show, func() {
		width, _ := c.Size()
		ui.Column(c).Width(580).MaxWidth(max(width-36, 0)).Padding(20).Gap(10).Children(func() {
			title := labels("review")
			if batch.complete {
				title = labels("results")
			}
			if batch.localPath != "" {
				title = labels("review_download")
				if batch.complete {
					title = labels("download_results")
				}
			}
			ui.Text(c, title).Bold()
			ui.Text(c, batch.destinationLabel()).Wrap()
			counts := make(map[string]int)
			var bytes int64
			for _, item := range batch.items {
				counts[item.status]++
				if item.transfers(batch.keepBoth) {
					bytes += item.fingerprint.Bytes
				}
			}
			if batch.confirm {
				ui.Text(c, fmt.Sprintf(labels("summary"), counts["new"]+counts["mkdir"], counts["identical"], counts["conflict"], byteSize(bytes))).Wrap()
				if counts["updated"] != 0 {
					ui.Text(c, fmt.Sprintf(labels("updated_count"), counts["updated"])).Wrap()
				}
				if counts["target_only"] != 0 || counts["unknown"] != 0 {
					ui.Text(c, fmt.Sprintf(labels("coverage"), counts["target_only"], counts["unknown"])).Wrap()
				}
			}
			rowHeight := max(34, c.Theme().FontSize+16)
			batch.list.RowHeight = rowHeight
			ui.List(c.Key("upload-items"), &batch.list, len(batch.items), func(index int) {
				item := batch.items[index]
				ui.Row(c.Key(index)).Height(rowHeight).Gap(8).FillWidth().AlignItems(ui.Center).Children(func() {
					name := item.name
					if item.receipt.Name != "" {
						name = path.Join(path.Dir(item.name), item.receipt.Name)
					}
					ui.Text(c, name).Grow(1).SingleLine()
					statusName := item.status
					if statusName == "mkdir" {
						statusName = "new"
					}
					status := ui.Text(c, labels(statusName)).SingleLine()
					if item.err != nil {
						status.Tooltip(item.err.Error())
					}
				})
			}).FillWidth().Height(min(260, float32(len(batch.items))*rowHeight))
			if batch.confirm && counts["conflict"] > 0 {
				ui.Checkbox(c.Key("remote-upload-batch-keep-both"), &batch.keepBoth, filesLabel(c, "option.keep_both"))
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				ui.Button(c, appLabel(c, "modal.close")).OnClick(func() { d.dismissRemoteUploadBatch(key) })
				if batch.confirm {
					ui.PrimaryButton(c, appLabel(c, "remote.transfer.confirm")).
						Disabled(counts["new"]+counts["mkdir"]+counts["updated"] == 0 && (!batch.keepBoth || counts["conflict"] == 0)).
						OnClick(func() { d.runRemoteUploadBatch(key, batch) })
				}
			})
		})
	})
	if !*show && !batch.running {
		d.dismissRemoteUploadBatch(key)
	}
}

func (batch *remoteUploadBatch) destinationLabel() string {
	label := batch.view.profile.Name + " / " + batch.view.workspace.Name + " / " + batch.view.root.Name
	if batch.directory != "" {
		label += "/" + batch.directory
	}
	if batch.localPath != "" {
		label += " → " + batch.localPath
	}
	return label
}
