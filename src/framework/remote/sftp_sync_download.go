package remote

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type SFTPDownloadBatchItem struct {
	Entry             Entry
	Fingerprint       library.TransferFingerprint
	Destination       string
	DirectoryIdentity string
	TargetDigest      string
}

func (c *Client) DownloadSmallSFTPBatch(ctx context.Context, workspace Workspace, root Root, directory string,
	destination *library.TransferDestination, items []SFTPDownloadBatchItem) (map[string]SFTPBatchReceipt, error) {
	ctx, err := c.TransferContext(ctx, workspace)
	if err != nil {
		return nil, err
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	if destination == nil || !root.Contains(directory) || len(items) < policy.SmallBatchMinFiles ||
		len(items) > policy.SmallBatchMaxFiles {
		return nil, ErrPermission
	}
	requests := make([]map[string]any, 0, len(items))
	expected := make(map[string]library.TransferFingerprint, len(items))
	targets := make(map[string]SFTPDownloadBatchItem, len(items))
	destinations := make(map[string]bool, len(items))
	pathBytes := 0
	for _, item := range items {
		entry := item.Entry
		member := entry.Path
		if directory != "" {
			var ok bool
			member, ok = strings.CutPrefix(entry.Path, directory+"/")
			if !ok {
				return nil, ErrPermission
			}
		}
		pathBytes += len(member)
		if !validTransferName(entry.Name) || entry.Kind != "file" || member == "" || !library.ValidTransferPath(member) ||
			path.Base(member) != entry.Name || pathBytes > library.TransferSmallBatchPathBytes || item.DirectoryIdentity == "" ||
			!library.ValidTransferPath(item.Destination) || path.Base(item.Destination) != entry.Name ||
			entry.AssetID <= 0 || entry.Revision == "" || item.Fingerprint.Bytes < 0 ||
			item.Fingerprint.Bytes > policy.SmallFileMaxBytes || !validTransferDigest(item.Fingerprint.SHA256) {
			return nil, ErrProtocol
		}
		if _, duplicate := expected[member]; duplicate {
			return nil, ErrTransferConflict
		}
		if destinations[item.Destination] {
			return nil, ErrTransferConflict
		}
		destinations[item.Destination] = true
		expected[member] = item.Fingerprint
		targets[member] = item
		requests = append(requests, map[string]any{"name": member, "asset_id": entry.AssetID, "revision": entry.Revision})
	}
	lease, endpoint, err := c.beginSFTP(ctx, workspace, "sftp_download_batch_begin", map[string]any{
		"root_id": root.ID, "directory": directory, "items": requests,
	})
	if err != nil {
		return nil, err
	}
	if lease.Name != "batch" || lease.Bytes < 1024 ||
		lease.Bytes > policy.BatchArchiveLimit() || !validTransferDigest(lease.Digest) {
		c.cancelSFTP(workspace, lease.ID)
		return nil, ErrProtocol
	}
	if lease.Resumable && c.recoveryDirectoryPath != "" {
		job := c.newRecovery(ctx, workspace, lease, false)
		job.LocalFolder, job.Directory, job.Batch, job.DownloadItems = destination.Path(), directory, true, items
		if err := c.saveLocalRecovery(ctx, job, nil); err != nil {
			c.cancelSFTP(workspace, lease.ID)
			return nil, err
		}
		job.PrefixSHA = hex.EncodeToString(sha256.New().Sum(nil))
		wire, err := c.fetchRecoveredWire(ctx, workspace, job, endpoint)
		if err != nil {
			return nil, err
		}
		defer wire.Close()
		results, err := c.recoveredBatchItems(ctx, job, destination, wire)
		if err == nil {
			c.clearLocalRecovery(lease.ID)
			c.cancelSFTP(workspace, lease.ID)
		}
		return results, err
	}
	defer c.cancelSFTP(workspace, lease.ID)
	var results map[string]SFTPBatchReceipt
	err = withTransferArchive(func(file *os.File) error {
		if err := c.receiveSFTP(ctx, workspace, lease, endpoint, file, nil); err != nil {
			return err
		}
		sections, err := verifySFTPDownloadArchive(ctx, file, expected)
		if err != nil {
			return err
		}
		results = make(map[string]SFTPBatchReceipt, len(sections))
		for _, section := range sections {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := targets[section.name]
			write := func(output *os.File) error {
				return library.CopyTransferPayload(ctx, output, io.NewSectionReader(file, section.offset, section.size), section.size, false)
			}
			var saved string
			var err error
			if item.TargetDigest != "" {
				saved, err = destination.ReplaceFile(ctx, item.Destination, item.DirectoryIdentity,
					item.TargetDigest, item.Fingerprint.SHA256, write)
			} else {
				saved, err = destination.CreateFile(ctx, item.Destination, item.DirectoryIdentity, false, write)
			}
			result := SFTPBatchReceipt{TransferResult: TransferResult{Name: item.Entry.Name, Path: saved,
				Bytes: section.size, Digest: expected[section.name].SHA256}}
			if err != nil {
				result.Problem = err.Error()
			}
			results[item.Destination] = result
		}
		return nil
	})
	return results, err
}

type sftpDownloadSection struct {
	name         string
	offset, size int64
}

func verifySFTPDownloadArchive(ctx context.Context, file *os.File, expected map[string]library.TransferFingerprint) ([]sftpDownloadSection, error) {
	archive := tar.NewReader(file)
	seen := make(map[string]bool)
	sections := make([]sftpDownloadSection, 0, len(expected))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		item, ok := expected[header.Name]
		if !ok || seen[header.Name] || header.Typeflag != tar.TypeReg || header.Size != item.Bytes {
			return nil, ErrStale
		}
		seen[header.Name] = true
		offset, err := file.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		if _, err := io.CopyN(hash, archive, header.Size); err != nil {
			return nil, err
		}
		if hex.EncodeToString(hash.Sum(nil)) != item.SHA256 {
			return nil, ErrStale
		}
		sections = append(sections, sftpDownloadSection{header.Name, offset, header.Size})
	}
	if len(sections) != len(expected) {
		return nil, ErrStale
	}
	return sections, nil
}

func (c *Client) DownloadComparedSFTPFile(ctx context.Context, workspace Workspace, root Root, source Entry,
	expected library.TransferFingerprint, destination *library.TransferDestination, relative, parentIdentity, targetDigest string,
	keepBoth bool) (TransferResult, error) {
	if destination == nil || root.ID == "" || source.Kind != "file" || !root.Contains(source.Path) ||
		source.AssetID <= 0 || source.Revision == "" || !expected.Exists || expected.Directory || !validTransferDigest(expected.SHA256) {
		return TransferResult{}, ErrPermission
	}
	ctx, err := c.TransferContext(ctx, workspace)
	if err != nil {
		return TransferResult{}, err
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	if expected.Bytes < 0 || expected.Bytes > policy.FileMaxBytes {
		return TransferResult{}, ErrPermission
	}
	lease, endpoint, err := c.beginSFTP(ctx, workspace, "sftp_download_begin", map[string]any{
		"root_id": root.ID, "path": source.Path, "asset_id": source.AssetID, "revision": source.Revision, "compress": true,
	})
	if err != nil {
		return TransferResult{}, err
	}
	if lease.Name != source.Name || lease.Bytes != expected.Bytes || lease.Digest != expected.SHA256 {
		c.cancelSFTP(workspace, lease.ID)
		return TransferResult{}, ErrStale
	}
	if lease.Resumable && c.recoveryDirectoryPath != "" {
		job := c.newRecovery(ctx, workspace, lease, false)
		job.LocalFolder, job.LocalPath, job.ParentIdentity, job.TargetDigest = destination.Path(), relative, parentIdentity, targetDigest
		if keepBoth {
			job.LocalPath, err = destination.AvailableFilePath(relative, parentIdentity)
		}
		if err == nil {
			err = c.saveLocalRecovery(ctx, job, nil)
		}
		if err != nil {
			c.cancelSFTP(workspace, lease.ID)
			return TransferResult{}, err
		}
		job.PrefixSHA = hex.EncodeToString(sha256.New().Sum(nil))
		result, err := c.continueRecoveredDownload(ctx, workspace, job, endpoint, nil)
		if result.Path != "" {
			result.Path = job.LocalPath
		}
		return result, err
	}
	defer c.cancelSFTP(workspace, lease.ID)
	write := func(file *os.File) error {
		return c.receiveSFTP(ctx, workspace, lease, endpoint, file, nil)
	}
	var name string
	if targetDigest != "" {
		name, err = destination.ReplaceFile(ctx, relative, parentIdentity, targetDigest, expected.SHA256, write)
	} else {
		name, err = destination.CreateFile(ctx, relative, parentIdentity, keepBoth, write)
	}
	if name == "" {
		return TransferResult{}, err
	}
	return TransferResult{Name: path.Base(name), Path: name, Bytes: expected.Bytes, Digest: expected.SHA256}, err
}
