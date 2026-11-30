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

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type SFTPBatchItem struct {
	Source            library.ImportSource
	Fingerprint       library.TransferFingerprint
	Relative          string
	DirectoryIdentity string
	TargetDigest      string
}

type SFTPBatchReceipt struct {
	TransferResult
	Problem string `json:"problem,omitempty"`
	Member  string `json:"member,omitempty"`
}

type sftpBatchUploadReceipt struct {
	TransferResult
	Batch struct {
		Items []SFTPBatchReceipt `json:"items"`
	} `json:"batch"`
}

func (c *Client) UploadSmallSFTPBatch(ctx context.Context, workspace Workspace, root Root, directory string,
	parentIdentity string, items []SFTPBatchItem) (map[string]SFTPBatchReceipt, error) {
	ctx, err := c.TransferContext(ctx, workspace)
	if err != nil {
		return nil, err
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	if root.ID == "" || !root.Contains(directory) || len(items) < policy.SmallBatchMinFiles || len(items) > policy.SmallBatchMaxFiles {
		return nil, ErrPermission
	}
	expected := make(map[string]struct{}, len(items))
	var members []map[string]string
	multipleDirectories := items[0].Relative != ""
	var results map[string]SFTPBatchReceipt
	err = withTransferArchive(func(file *os.File) error {
		archive := tar.NewWriter(library.LimitTransferArchive(file, policy.BatchArchiveLimit()))
		pathBytes := 0
		for _, item := range items {
			name := item.Source.Name()
			if !validTransferName(name) || item.Source.IsDirectory() {
				return ErrPermission
			}
			if multipleDirectories {
				if item.Relative == "" || !library.ValidTransferPath(item.Relative) || path.Base(item.Relative) != name || item.DirectoryIdentity == "" {
					return ErrPermission
				}
				name = item.Relative
				member := map[string]string{"path": name, "directory_identity": item.DirectoryIdentity}
				if item.TargetDigest != "" {
					if !validTransferDigest(item.TargetDigest) {
						return ErrPermission
					}
					member["target_sha256"] = item.TargetDigest
				}
				members = append(members, member)
			}
			pathBytes += len(name)
			if pathBytes > library.TransferSmallBatchPathBytes {
				return ErrPermission
			}
			if _, exists := expected[name]; exists {
				return ErrTransferConflict
			}
			expected[name] = struct{}{}
			if err := writeSFTPBatchItem(ctx, archive, name, item); err != nil {
				return err
			}
		}
		if err := archive.Close(); err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		size := info.Size()
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		digest, err := transferFileDigest(ctx, file, size)
		if err != nil {
			return err
		}
		payload, wireSize, err := library.CompressTransfer(ctx, file, size, true, "")
		if err != nil {
			return err
		}
		var gzipBytes int64
		if payload == nil {
			payload = file
		} else {
			defer os.Remove(payload.Name())
			defer payload.Close()
			gzipBytes = wireSize
		}
		request := map[string]any{
			"root_id": root.ID, "directory": directory, "name": "batch", "tree": true,
			"batch": true, "bytes": size, "sha256": digest, "gzip_bytes": gzipBytes,
		}
		if parentIdentity != "" {
			request["directory_identity"] = parentIdentity
		}
		if multipleDirectories {
			request["members"] = members
		}
		lease, endpoint, err := c.beginSFTP(ctx, workspace, "sftp_upload_begin", request)
		if err != nil {
			return err
		}
		var retained bool
		defer func() {
			if retained {
				c.pauseRecovery(workspace, lease.ID)
			} else {
				c.cancelSFTP(workspace, lease.ID)
			}
		}()
		if lease.Name != "batch" || lease.Bytes != size || lease.Digest != digest || lease.GzipBytes != gzipBytes {
			return ErrProtocol
		}
		snapshot := make([]string, 0, len(expected))
		for name := range expected {
			snapshot = append(snapshot, name)
		}
		retained, err = c.trackUpload(ctx, workspace, lease, directory, false, payload, snapshot)
		if err != nil {
			retained = false
			return err
		}
		if err := c.sendSFTP(ctx, workspace, lease, endpoint, payload, wireSize); err != nil {
			return err
		}
		var receipt sftpBatchUploadReceipt
		err = c.tool(ctx, "transfer.sftp_upload_commit", workspace, map[string]string{"transfer_id": lease.ID}, &receipt)
		if err != nil && len(receipt.Batch.Items) == 0 && ctx.Err() == nil {
			if recovered, problem, ok := findSFTPReceipt[sftpBatchUploadReceipt](ctx, c, workspace, lease.ID); ok {
				receipt, err = recovered, problem
			}
		}
		if err != nil && len(receipt.Batch.Items) == 0 {
			return err
		}
		if receipt.Bytes != size || receipt.Digest != digest || len(receipt.Batch.Items) != len(expected) {
			return ErrProtocol
		}
		verified := make(map[string]SFTPBatchReceipt, len(expected))
		for _, item := range receipt.Batch.Items {
			name := item.Name
			if multipleDirectories {
				name = item.Member
			}
			_, wanted := expected[name]
			_, duplicate := verified[name]
			if !wanted || duplicate || item.Name != path.Base(name) || item.Path != "" && item.Path != path.Join(directory, name) {
				return ErrProtocol
			}
			verified[name] = item
		}
		results = verified
		c.clearLocalRecovery(lease.ID)
		retained = false
		return err
	})
	return results, err
}

func writeSFTPBatchItem(ctx context.Context, tarFile *tar.Writer, name string, item SFTPBatchItem) error {
	policy, _ := library.ActiveTransferPolicy(ctx)
	return item.Source.ReadRegular(ctx, func(file *os.File, size int64) error {
		if size > policy.SmallFileMaxBytes || size != item.Fingerprint.Bytes || item.Fingerprint.Directory {
			return ErrStale
		}
		if err := tarFile.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, Size: size}); err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.CopyN(io.MultiWriter(tarFile, hash), file, size); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.Fingerprint.SHA256 != hex.EncodeToString(hash.Sum(nil)) {
			return errors.Join(ErrStale, errors.New("a batched file changed after comparison"))
		}
		return nil
	})
}
