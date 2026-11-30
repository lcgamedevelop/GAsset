package remote

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const transferChunkSize = 128 * 1024
const transferPrefix = "gasset.framework.transfer."

var ErrTransferPublished = errors.New("the upload was published but needs verification")

type TransferCapabilities struct {
	Download          bool
	Upload            bool
	DownloadTree      bool
	UploadTree        bool
	SFTP              bool
	Compare           bool
	Inspect           bool
	DirectoryIdentity bool
	DownloadBatch     bool
	MoveSFTP          bool
	HostPolicy        bool
	Resumable         bool
}

func (c *Client) TransferCapabilities(ctx context.Context, workspace Workspace) (TransferCapabilities, error) {
	if err := checkWorkspace(workspace); err != nil {
		return TransferCapabilities{}, err
	}
	var tools []string
	cursor := ""
	for page := 0; page < 32; page++ {
		var result struct {
			Tools []struct{ Name string } `json:"tools"`
			Next  string                  `json:"nextCursor"`
		}
		if err := c.post(ctx, "tools/list", "", workspace, cursor, &result); err != nil {
			return TransferCapabilities{}, err
		}
		for _, tool := range result.Tools {
			if strings.HasPrefix(tool.Name, transferPrefix) {
				tools = append(tools, strings.TrimPrefix(tool.Name, transferPrefix))
			}
		}
		if result.Next == "" {
			break
		}
		if result.Next == cursor {
			return TransferCapabilities{}, ErrProtocol
		}
		cursor = result.Next
	}
	return describeTransfers(tools), nil
}

func describeTransfers(tools []string) TransferCapabilities {
	if slices.Contains(tools, "sftp_issue_credential") && slices.Contains(tools, "sftp_cancel") &&
		slices.Contains(tools, "sftp_download_begin") {
		write := slices.Contains(tools, "sftp_upload_begin") && slices.Contains(tools, "sftp_upload_commit")
		return TransferCapabilities{SFTP: true, Download: true, DownloadTree: true, Upload: write, UploadTree: write,
			Inspect:           slices.Contains(tools, "sftp_compare_target"),
			DirectoryIdentity: slices.Contains(tools, "sftp_directory_identity"),
			DownloadBatch:     slices.Contains(tools, "sftp_download_batch_begin"),
			Compare:           write && slices.Contains(tools, "sftp_compare_target"), MoveSFTP: write && slices.Contains(tools, "sftp_move_finalize"),
			HostPolicy: slices.Contains(tools, "sftp_policy"),
			Resumable:  slices.Contains(tools, "sftp_resume") && slices.Contains(tools, "sftp_pause")}
	}
	cancel := slices.Contains(tools, "cancel")
	read := cancel && slices.Contains(tools, "download_read")
	write := cancel && slices.Contains(tools, "upload_write") && slices.Contains(tools, "upload_commit")
	return TransferCapabilities{
		Download:     read && slices.Contains(tools, "download_begin"),
		DownloadTree: read && slices.Contains(tools, "download_tree_begin"),
		Upload:       write && slices.Contains(tools, "upload_begin"),
		UploadTree:   write && slices.Contains(tools, "upload_tree_begin"),
	}
}

// TransferContext pins the negotiated settings for one comparison or transfer.
func (c *Client) TransferContext(ctx context.Context, workspace Workspace) (context.Context, error) {
	if _, pinned := library.ActiveTransferPolicy(ctx); pinned {
		return ctx, nil
	}
	caps, err := c.TransferCapabilities(ctx, workspace)
	if err != nil || !caps.HostPolicy {
		return ctx, err
	}
	var policy library.TransferPolicy
	if err := c.tool(ctx, "transfer.sftp_policy", workspace, struct{}{}, &policy); err != nil {
		return ctx, err
	}
	if err := policy.Validate(); err != nil {
		return ctx, ErrProtocol
	}
	return library.WithTransferPolicy(ctx, policy), nil
}

type TransferResult struct {
	Name               string            `json:"name"`
	Path               string            `json:"path"`
	Bytes              int64             `json:"bytes"`
	Digest             string            `json:"sha256"`
	OperationID        library.UndoToken `json:"operation_id,omitempty"`
	UndoToken          library.UndoToken `json:"undo_token,omitempty"`
	PublicationPending bool              `json:"publication_pending,omitempty"`
}

func (c *Client) Download(ctx context.Context, workspace Workspace, root Root, source Entry,
	destination string, progress func(int64, int64)) (TransferResult, error) {
	return c.download(ctx, workspace, root, source, destination, progress, false)
}

func (c *Client) DownloadSFTP(ctx context.Context, workspace Workspace, root Root, source Entry,
	destination string, progress func(int64, int64)) (TransferResult, error) {
	return c.download(ctx, workspace, root, source, destination, progress, true)
}

func (c *Client) download(ctx context.Context, workspace Workspace, root Root, source Entry,
	destination string, progress func(int64, int64), useSFTP bool) (TransferResult, error) {
	if err := checkWorkspace(workspace); err != nil {
		return TransferResult{}, err
	}
	tree := source.Kind == "directory"
	if root.ID == "" || !root.Contains(source.Path) || source.Kind != "file" && !tree ||
		!validTransferName(source.Name) || source.Name != path.Base(source.Path) {
		return TransferResult{}, ErrPermission
	}
	if !filepath.IsAbs(destination) || !library.ValidName(filepath.Base(destination)) {
		return TransferResult{}, errors.New("choose a valid local destination")
	}
	if _, err := os.Lstat(destination); err == nil {
		return TransferResult{}, ErrTransferConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return TransferResult{}, err
	}
	var lease sftpLease
	var endpoint sftpEndpoint
	begin := "transfer.download_begin"
	if tree {
		begin = "transfer.download_tree_begin"
	}
	if useSFTP {
		var err error
		ctx, err = c.TransferContext(ctx, workspace)
		if err != nil {
			return TransferResult{}, err
		}
		lease, endpoint, err = c.beginSFTP(ctx, workspace, "sftp_download_begin", map[string]any{
			"root_id": root.ID, "path": source.Path, "tree": tree, "asset_id": source.AssetID, "revision": source.Revision,
			"compress": true,
		})
		if err != nil {
			return TransferResult{}, err
		}
	} else {
		if err := c.tool(ctx, begin, workspace,
			map[string]string{"root_id": root.ID, "path": source.Path}, &lease); err != nil {
			return TransferResult{}, err
		}
		if validLeaseID(lease.ID) {
			defer c.cancelTransfer(workspace, lease.ID)
		}
	}
	if !validLeaseID(lease.ID) {
		return TransferResult{}, ErrProtocol
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	if lease.Name != source.Name || lease.Bytes < 0 || lease.Bytes > policy.PayloadLimit(tree) ||
		!validTransferDigest(lease.Digest) {
		if useSFTP {
			c.cancelSFTP(workspace, lease.ID)
		}
		return TransferResult{}, ErrProtocol
	}
	if !tree && lease.Bytes != source.Bytes {
		if useSFTP {
			c.cancelSFTP(workspace, lease.ID)
		}
		return TransferResult{}, ErrStale
	}
	if useSFTP && lease.Resumable && c.recoveryDirectoryPath != "" {
		job := c.newRecovery(ctx, workspace, lease, false)
		job.LocalFolder, job.LocalPath, job.Tree = filepath.Dir(destination), filepath.Base(destination), tree
		target, err := library.OpenTransferDestination(job.LocalFolder)
		if err == nil {
			job.ParentIdentity, err = target.StableIdentity()
			_ = target.Close()
		}
		if err == nil {
			err = c.saveLocalRecovery(ctx, job, nil)
		}
		if err != nil {
			c.cancelSFTP(workspace, lease.ID)
			return TransferResult{}, err
		}
		job.PrefixSHA = hex.EncodeToString(sha256.New().Sum(nil))
		return c.continueRecoveredDownload(ctx, workspace, job, endpoint, progress)
	}
	if useSFTP {
		defer c.cancelSFTP(workspace, lease.ID)
	}
	receive := func(file *os.File) error {
		if useSFTP {
			return c.receiveSFTP(ctx, workspace, lease, endpoint, file, progress)
		}
		return c.downloadBytes(ctx, workspace, lease.ID, lease.TransferResult, file, progress)
	}
	var err error
	if tree {
		err = restoreDownloadedTree(ctx, destination, receive)
	} else {
		err = library.CreateFileContext(ctx, destination, receive)
	}
	if errors.Is(err, os.ErrExist) || errors.Is(err, library.ErrConflict) {
		err = ErrTransferConflict
	}
	if err != nil {
		return TransferResult{}, err
	}
	return TransferResult{Name: lease.Name, Path: destination, Bytes: lease.Bytes, Digest: lease.Digest}, nil
}

func restoreDownloadedTree(ctx context.Context, destination string, receive func(*os.File) error) error {
	return withTransferArchive(func(archive *os.File) error {
		if err := receive(archive); err != nil {
			return err
		}
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return library.CreateDirectoryContext(ctx, destination, func(stage *os.Root) error {
			return library.ExtractTransferTree(ctx, archive, stage)
		})
	})
}

func (c *Client) downloadBytes(ctx context.Context, workspace Workspace, id string, meta TransferResult,
	destination io.Writer, progress func(int64, int64)) error {
	digest := sha256.New()
	sink := io.MultiWriter(destination, digest)
	for position := int64(0); position < meta.Bytes; {
		var chunk struct {
			Data       string `json:"data"`
			NextOffset int64  `json:"next_offset"`
			End        bool   `json:"end"`
		}
		limit := min(int64(transferChunkSize), meta.Bytes-position)
		if err := c.tool(ctx, "transfer.download_read", workspace,
			map[string]any{"transfer_id": id, "offset": position, "limit": limit}, &chunk); err != nil {
			return err
		}
		data, err := base64.StdEncoding.Strict().DecodeString(chunk.Data)
		if err != nil || len(data) == 0 || int64(len(data)) > limit ||
			chunk.NextOffset != position+int64(len(data)) || chunk.End != (chunk.NextOffset == meta.Bytes) {
			return ErrProtocol
		}
		if _, err := sink.Write(data); err != nil {
			return err
		}
		position = chunk.NextOffset
		if progress != nil {
			progress(position, meta.Bytes)
		}
	}
	if hex.EncodeToString(digest.Sum(nil)) != meta.Digest {
		return errors.New("the downloaded file did not match the server checksum")
	}
	return nil
}

func (c *Client) Upload(ctx context.Context, workspace Workspace, root Root, directory string,
	source library.ImportSource, keepBoth bool, progress func(int64, int64)) (TransferResult, error) {
	return c.upload(ctx, workspace, root, directory, source, keepBoth, progress, false, nil, "", "")
}

func (c *Client) UploadSFTP(ctx context.Context, workspace Workspace, root Root, directory string,
	source library.ImportSource, keepBoth bool, progress func(int64, int64)) (TransferResult, error) {
	return c.upload(ctx, workspace, root, directory, source, keepBoth, progress, true, nil, "", "")
}

func (c *Client) UploadComparedSFTP(ctx context.Context, workspace Workspace, root Root, directory string,
	source library.ImportSource, expected library.TransferFingerprint, parentIdentity, targetDigest string,
	keepBoth bool, progress func(int64, int64)) (TransferResult, error) {
	return c.upload(ctx, workspace, root, directory, source, keepBoth, progress, true, &expected, parentIdentity, targetDigest)
}

func (c *Client) SFTPDirectoryIdentity(ctx context.Context, workspace Workspace, root Root, directory string) (string, error) {
	if root.ID == "" || !root.Contains(directory) {
		return "", ErrPermission
	}
	var reply struct {
		Identity string `json:"directory_identity"`
	}
	err := c.tool(ctx, "transfer.sftp_directory_identity", workspace, map[string]string{"root_id": root.ID, "directory": directory}, &reply)
	if err == nil && reply.Identity == "" {
		err = ErrProtocol
	}
	return reply.Identity, err
}

func (c *Client) CompareSFTPTarget(ctx context.Context, workspace Workspace, root Root, directory, name string) (library.TransferFingerprint, error) {
	return c.inspectSFTPTarget(ctx, workspace, root, directory, name, false)
}

func (c *Client) InspectSFTPTargetKind(ctx context.Context, workspace Workspace, root Root, directory, name string) (library.TransferFingerprint, error) {
	return c.inspectSFTPTarget(ctx, workspace, root, directory, name, true)
}

func (c *Client) inspectSFTPTarget(ctx context.Context, workspace Workspace, root Root, directory, name string, kindOnly bool) (library.TransferFingerprint, error) {
	if root.ID == "" || !root.Contains(directory) || !validTransferName(name) {
		return library.TransferFingerprint{}, ErrPermission
	}
	var result library.TransferFingerprint
	args := map[string]any{
		"root_id": root.ID, "directory": directory, "name": name, "kind_only": kindOnly,
	}
	policy, pinned := library.ActiveTransferPolicy(ctx)
	if pinned {
		args["policy_revision"] = policy.Revision()
	}
	err := c.tool(ctx, "transfer.sftp_compare_target", workspace, args, &result)
	if err == nil && !kindOnly && result.Exists && (result.Bytes < 0 || result.Bytes > policy.PayloadLimit(result.Directory) || !validTransferDigest(result.SHA256)) {
		err = ErrProtocol
	}
	return result, err
}

func (c *Client) upload(ctx context.Context, workspace Workspace, root Root, directory string,
	source library.ImportSource, keepBoth bool, progress func(int64, int64), useSFTP bool, expected *library.TransferFingerprint,
	parentIdentity, targetDigest string) (TransferResult, error) {
	if err := checkWorkspace(workspace); err != nil {
		return TransferResult{}, err
	}
	if root.ID == "" || !root.Contains(directory) {
		return TransferResult{}, ErrPermission
	}
	if useSFTP {
		var err error
		ctx, err = c.TransferContext(ctx, workspace)
		if err != nil {
			return TransferResult{}, err
		}
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	var name, digest, id string
	var retained bool
	var size int64
	defer func() {
		if id != "" {
			if useSFTP {
				if retained {
					c.pauseRecovery(workspace, id)
				} else {
					c.cancelSFTP(workspace, id)
				}
			} else {
				c.cancelTransfer(workspace, id)
			}
		}
	}()
	begin := "transfer.upload_begin"
	if source.IsDirectory() {
		begin = "transfer.upload_tree_begin"
	}
	err := readUploadSource(ctx, source, func(file *os.File, bytes int64) error {
		name, size = source.Name(), bytes
		if !validTransferName(name) {
			return errors.New("the selected file name cannot be sent to this server")
		}
		if size < 0 || size > policy.PayloadLimit(source.IsDirectory()) {
			return errors.New("the selected file or archive exceeds the transfer size setting")
		}
		var err error
		digest, err = transferFileDigest(ctx, file, size)
		if err != nil {
			return err
		}
		if expected != nil {
			current := library.TransferFingerprint{Exists: true, Bytes: size, SHA256: digest}
			if source.IsDirectory() {
				current, err = library.FingerprintTransferArchive(ctx, file)
				if err != nil {
					return err
				}
			}
			if current != *expected {
				return ErrStale
			}
		}
		if useSFTP {
			packed, wireSize, err := library.CompressTransfer(ctx, file, size, source.IsDirectory(), "")
			if err != nil {
				return err
			}
			payload := file
			var gzipBytes int64
			if packed != nil {
				defer os.Remove(packed.Name())
				defer packed.Close()
				payload, gzipBytes = packed, wireSize
			}
			request := map[string]any{
				"root_id": root.ID, "directory": directory, "name": name, "bytes": size, "sha256": digest,
				"keep_both": keepBoth, "tree": source.IsDirectory(), "gzip_bytes": gzipBytes,
			}
			if parentIdentity != "" {
				request["directory_identity"] = parentIdentity
			}
			if targetDigest != "" {
				request["target_sha256"] = targetDigest
			}
			lease, endpoint, err := c.beginSFTP(ctx, workspace, "sftp_upload_begin", request)
			if err != nil {
				return err
			}
			id = lease.ID
			if lease.Name != name || lease.Bytes != size || lease.Digest != digest || lease.GzipBytes != gzipBytes {
				return ErrProtocol
			}
			recorded, err := c.trackUpload(ctx, workspace, lease, directory, keepBoth, payload, nil)
			if err != nil {
				return err
			}
			retained = recorded
			if err := c.sendSFTP(ctx, workspace, lease, endpoint, payload, wireSize); err != nil {
				return err
			}
			if progress != nil {
				progress(size, size)
			}
			return nil
		}
		var lease transferOffset
		err = c.tool(ctx, begin, workspace, map[string]any{
			"root_id": root.ID, "directory": directory, "name": name, "bytes": size, "sha256": digest, "keep_both": keepBoth,
		}, &lease)
		if err != nil {
			return err
		}
		if !validLeaseID(lease.ID) {
			return ErrProtocol
		}
		id = lease.ID
		if lease.Next != 0 {
			return ErrProtocol
		}
		return c.uploadFile(ctx, workspace, file, id, size, progress)
	})
	if err != nil {
		return TransferResult{}, err
	}
	result, err := c.commitUpload(ctx, workspace, id, useSFTP)
	if err != nil && result.Path == "" {
		return TransferResult{}, err
	}
	if result.Bytes != size || result.Digest != digest || !validTransferName(result.Name) ||
		result.Path != path.Join(directory, result.Name) || !keepBoth && result.Name != name {
		return TransferResult{}, ErrProtocol
	}
	c.clearLocalRecovery(id)
	id = ""
	if err != nil {
		return result, errors.Join(ErrTransferPublished, err)
	}
	return result, nil
}

func (c *Client) commitUpload(ctx context.Context, workspace Workspace, id string, sftp bool) (TransferResult, error) {
	var result TransferResult
	commit := "transfer.upload_commit"
	if sftp {
		commit = "transfer.sftp_upload_commit"
	}
	err := c.tool(ctx, commit, workspace, map[string]string{"transfer_id": id}, &result)
	if sftp && err != nil && result.Path == "" && ctx.Err() == nil {
		if recovered, problem, ok := findSFTPReceipt[TransferResult](ctx, c, workspace, id); ok && recovered.Path != "" {
			return recovered, problem
		}
	}
	return result, err
}

func readUploadSource(ctx context.Context, source library.ImportSource, read func(*os.File, int64) error) error {
	if !source.IsDirectory() {
		return source.ReadRegular(ctx, read)
	}
	return withTransferArchive(func(archive *os.File) error {
		if err := source.WriteTreeArchive(ctx, archive, nil); err != nil {
			return err
		}
		info, err := archive.Stat()
		if err != nil {
			return err
		}
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return read(archive, info.Size())
	})
}

func withTransferArchive(use func(*os.File) error) error {
	archive, err := os.CreateTemp("", "gasset-tree-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	return errors.Join(use(archive), archive.Close())
}

type transferOffset struct {
	ID   string `json:"transfer_id"`
	Next int64  `json:"next_offset"`
}

func (c *Client) uploadFile(ctx context.Context, workspace Workspace, source io.Reader, id string,
	size int64, progress func(int64, int64)) error {
	buffer := make([]byte, transferChunkSize)
	for position := int64(0); position < size; {
		chunk := buffer[:min(int64(len(buffer)), size-position)]
		if _, err := io.ReadFull(source, chunk); err != nil {
			return fmt.Errorf("read selected file: %w", err)
		}
		var result transferOffset
		if err := c.tool(ctx, "transfer.upload_write", workspace, map[string]any{
			"transfer_id": id, "offset": position, "data": base64.StdEncoding.EncodeToString(chunk),
		}, &result); err != nil {
			return err
		}
		if result.ID != id || result.Next != position+int64(len(chunk)) {
			return ErrProtocol
		}
		position = result.Next
		if progress != nil {
			progress(position, size)
		}
	}
	return nil
}

func transferFileDigest(ctx context.Context, file *os.File, size int64) (string, error) {
	hash := sha256.New()
	for unread := size; unread > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		count, err := io.CopyN(hash, file, min(unread, 1<<20))
		if err != nil {
			return "", err
		}
		unread -= count
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (c *Client) cancelTransfer(workspace Workspace, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.tool(ctx, "transfer.cancel", workspace, map[string]string{"transfer_id": id}, &struct{}{})
}

func validLeaseID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && !strings.ContainsAny(id, " /\\\r\n\t\x00")
}

func validTransferName(name string) bool {
	return library.ValidName(name) && cleanRelative(name) && path.Base(name) == name
}

func validTransferDigest(digest string) bool {
	if len(digest) != 2*sha256.Size || strings.ToLower(digest) != digest {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}
