package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const recoveryVersion = 1

type RecoverableTransfer struct {
	ID, Name, WorkspaceID string
	Upload                bool
	Bytes, Confirmed      int64
}

type sftpLocalRecovery struct {
	Version int
	RecoverableTransfer
	Server, Account, Grant                 string
	Expires                                time.Time
	Policy                                 library.TransferPolicy
	Lease                                  sftpLease
	Directory                              string
	LocalFolder, LocalPath, ParentIdentity string
	KeepBoth, Tree, Batch                  bool
	TargetDigest                           string
	WireSHA, PrefixSHA                     string
	UploadMembers                          []string
	DownloadItems                          []SFTPDownloadBatchItem
}

func (c *Client) recoveryDirectory(id string) string {
	return filepath.Join(c.recoveryDirectoryPath, id)
}

func recoveryID(id string) bool {
	if len(id) != 26 {
		return false
	}
	return strings.IndexFunc(id, func(char rune) bool {
		return !(char >= 'A' && char <= 'Z' || char >= '2' && char <= '7')
	}) < 0
}

func (c *Client) transferRecord(id string) (sftpLocalRecovery, error) {
	if c.recoveryDirectoryPath == "" || !recoveryID(id) {
		return sftpLocalRecovery{}, ErrStale
	}
	name := filepath.Join(c.recoveryDirectory(id), "checkpoint.json")
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return sftpLocalRecovery{}, ErrStale
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return sftpLocalRecovery{}, err
	}
	var job sftpLocalRecovery
	if json.Unmarshal(data, &job) != nil || job.Version != recoveryVersion || job.ID != id || job.Lease.ID != id ||
		job.Server != c.identity.ServerID || job.Account != c.identity.AccountID || job.Grant != c.identity.GrantRevision ||
		job.Policy.Validate() != nil || job.Confirmed < 0 || job.Confirmed > job.wireSize() {
		return sftpLocalRecovery{}, ErrStale
	}
	return job, nil
}

func (c *Client) RecoverableTransfers() ([]RecoverableTransfer, error) {
	if c.recoveryDirectoryPath == "" {
		return nil, nil
	}
	dirs, err := os.ReadDir(c.recoveryDirectoryPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []RecoverableTransfer
	for _, dir := range dirs {
		if !dir.IsDir() || !recoveryID(dir.Name()) {
			continue
		}
		job, err := c.transferRecord(dir.Name())
		if err == nil && job.Expires.After(time.Now()) {
			jobs = append(jobs, job.RecoverableTransfer)
		}
	}
	return jobs, nil
}

func (c *Client) newRecovery(ctx context.Context, workspace Workspace, lease sftpLease, upload bool) sftpLocalRecovery {
	policy, _ := library.ActiveTransferPolicy(ctx)
	return sftpLocalRecovery{
		Version: recoveryVersion, RecoverableTransfer: RecoverableTransfer{ID: lease.ID, Name: lease.Name,
			WorkspaceID: workspace.ID, Upload: upload, Bytes: lease.Bytes},
		Server: c.identity.ServerID, Account: c.identity.AccountID, Grant: c.identity.GrantRevision,
		Expires: time.Now().Add(24 * time.Hour), Policy: policy, Lease: lease,
	}
}

func (job sftpLocalRecovery) wireSize() int64 {
	if job.Lease.GzipBytes > 0 {
		return job.Lease.GzipBytes
	}
	return job.Lease.Bytes
}

func (c *Client) writeLocalCheckpoint(ctx context.Context, job sftpLocalRecovery) error {
	return library.ReplaceFileContext(ctx, filepath.Join(c.recoveryDirectory(job.ID), "checkpoint.json"),
		func(file *os.File) error { return json.NewEncoder(file).Encode(job) })
}

func (c *Client) saveLocalRecovery(ctx context.Context, job sftpLocalRecovery, input io.ReaderAt) error {
	if !recoveryID(job.ID) {
		return ErrProtocol
	}
	if err := os.MkdirAll(c.recoveryDirectoryPath, 0o700); err != nil {
		return err
	}
	directories, err := os.ReadDir(c.recoveryDirectoryPath)
	if err != nil {
		return err
	}
	var remaining = 4 * max(job.Policy.FileMaxBytes, job.Policy.ArchiveMaxBytes)
	count := 0
	for _, directory := range directories {
		if !directory.IsDir() || !recoveryID(directory.Name()) {
			continue
		}
		existing, err := c.transferRecord(directory.Name())
		if err != nil {
			continue
		}
		if !existing.Expires.After(time.Now()) {
			_ = os.RemoveAll(c.recoveryDirectory(existing.ID))
			continue
		}
		count++
		remaining -= existing.wireSize()
	}
	if count >= 64 || remaining < job.wireSize() {
		return errors.New("the saved transfer staging budget is exhausted")
	}
	directory := c.recoveryDirectory(job.ID)
	if err := os.Mkdir(directory, 0o700); err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.RemoveAll(directory)
		}
	}()
	if err := library.CreateFileContext(ctx, filepath.Join(directory, "wire"), func(file *os.File) error {
		if input == nil {
			return nil
		}
		wire := io.NewSectionReader(input, 0, job.wireSize())
		digest := sha256.New()
		if err := library.CopyTransferPayload(ctx, io.MultiWriter(file, digest), wire, job.wireSize(), false); err != nil {
			return err
		}
		job.WireSHA = hex.EncodeToString(digest.Sum(nil))
		if job.Lease.GzipBytes == 0 && job.WireSHA != job.Lease.Digest {
			return ErrStale
		}
		return nil
	}); err != nil {
		return err
	}
	job.PrefixSHA = hex.EncodeToString(sha256.New().Sum(nil))
	if err := c.writeLocalCheckpoint(ctx, job); err != nil {
		return err
	}
	saved = true
	return nil
}

func (c *Client) pauseRecovery(workspace Workspace, id string) {
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	var checkpoint struct {
		Next   int64  `json:"next_offset"`
		Digest string `json:"sha256"`
	}
	if err := c.tool(ctx, "transfer.sftp_pause", workspace, map[string]string{"transfer_id": id}, &checkpoint); err != nil {
		return
	}
	c.recordUploadCheckpoint(ctx, id, checkpoint.Next, checkpoint.Digest)
}

func (c *Client) recordUploadCheckpoint(ctx context.Context, id string, next int64, digest string) {
	if job, err := c.transferRecord(id); err == nil && job.Upload && validTransferDigest(digest) &&
		next >= job.Confirmed && next <= job.wireSize() {
		job.Confirmed, job.PrefixSHA = next, digest
		_ = c.writeLocalCheckpoint(ctx, job)
	}
}

func (c *Client) clearLocalRecovery(id string) {
	if c.recoveryDirectoryPath != "" && recoveryID(id) {
		_ = os.RemoveAll(c.recoveryDirectory(id))
	}
}

func (c *Client) DiscardRecoverableTransfer(ctx context.Context, workspace Workspace, id string) error {
	job, err := c.transferRecord(id)
	if err != nil || job.WorkspaceID != workspace.ID {
		return ErrPermission
	}
	var result struct {
		Canceled bool `json:"canceled"`
	}
	if err := c.tool(ctx, "transfer.sftp_cancel", workspace, map[string]string{"transfer_id": id}, &result); err != nil {
		return err
	}
	if !result.Canceled {
		return errors.New("the saved transfer could not be canceled on the server")
	}
	c.clearLocalRecovery(id)
	return nil
}

func (c *Client) trackUpload(ctx context.Context, workspace Workspace, lease sftpLease, directory string, keepBoth bool,
	input io.ReaderAt, members []string) (bool, error) {
	if c.recoveryDirectoryPath == "" || !lease.Resumable {
		return false, nil
	}
	job := c.newRecovery(ctx, workspace, lease, true)
	job.Directory, job.KeepBoth = directory, keepBoth
	job.Batch, job.UploadMembers = len(members) != 0, members
	return true, c.saveLocalRecovery(ctx, job, input)
}

func (c *Client) ResumeRecoverableTransfer(ctx context.Context, workspace Workspace, id string, progress func(int64, int64)) (TransferResult, error) {
	job, err := c.transferRecord(id)
	if err != nil || job.WorkspaceID != workspace.ID || !job.Expires.After(time.Now()) {
		return TransferResult{}, ErrStale
	}
	ctx = library.WithTransferPolicy(ctx, job.Policy)
	if job.Upload {
		if job.Batch {
			if receipt, problem, ok := findSFTPReceipt[sftpBatchUploadReceipt](ctx, c, workspace, id); ok {
				return c.finishRecoveredBatch(job, receipt, problem)
			}
		} else if receipt, problem, ok := findSFTPReceipt[TransferResult](ctx, c, workspace, id); ok {
			return c.finishRecoveredUpload(job, receipt, problem)
		}
	}
	args := map[string]any{"transfer_id": id}
	if !job.Upload {
		args["next_offset"], args["sha256"] = job.Confirmed, job.PrefixSHA
	}
	current, endpoint, err := c.beginSFTP(ctx, workspace, "sftp_resume", args)
	if err != nil {
		return TransferResult{}, err
	}
	if current.ID != job.ID || current.Name != job.Lease.Name || current.Bytes != job.Lease.Bytes ||
		current.Digest != job.Lease.Digest || current.GzipBytes != job.Lease.GzipBytes || current.Upload != job.Upload {
		return TransferResult{}, ErrProtocol
	}
	if !job.Upload {
		if current.NextOffset != job.Confirmed || current.PrefixSHA != job.PrefixSHA {
			return TransferResult{}, ErrProtocol
		}
		return c.continueRecoveredDownload(ctx, workspace, job, endpoint, progress)
	}
	defer c.pauseRecovery(workspace, id)
	file, err := os.Open(filepath.Join(c.recoveryDirectory(id), "wire"))
	if err != nil {
		return TransferResult{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() != job.wireSize() || current.NextOffset < 0 || current.NextOffset > job.wireSize() {
		return TransferResult{}, ErrStale
	}
	full, err := transferFileDigest(ctx, file, info.Size())
	if err != nil || full != job.WireSHA {
		return TransferResult{}, errors.Join(ErrStale, err)
	}
	prefix, err := transferFileDigest(ctx, file, current.NextOffset)
	if err != nil || prefix != current.PrefixSHA {
		return TransferResult{}, errors.Join(ErrStale, err)
	}
	if err := c.uploadWithDurableCheckpoints(ctx, workspace, current, endpoint, file, current.NextOffset, job.wireSize()); err != nil {
		return TransferResult{}, err
	}
	if progress != nil {
		progress(job.Bytes, job.Bytes)
	}
	if job.Batch {
		var receipt sftpBatchUploadReceipt
		err := c.tool(ctx, "transfer.sftp_upload_commit", workspace, map[string]string{"transfer_id": id}, &receipt)
		return c.finishRecoveredBatch(job, receipt, err)
	}
	receipt, err := c.commitUpload(ctx, workspace, id, true)
	return c.finishRecoveredUpload(job, receipt, err)
}

func (c *Client) finishRecoveredUpload(job sftpLocalRecovery, receipt TransferResult, err error) (TransferResult, error) {
	if err != nil && receipt.Path == "" {
		return receipt, err
	}
	if receipt.Digest != job.Lease.Digest || receipt.Bytes != job.Bytes || !validTransferName(receipt.Name) ||
		receipt.Path != path.Join(job.Directory, receipt.Name) || !job.KeepBoth && receipt.Name != job.Name {
		return TransferResult{}, ErrProtocol
	}
	c.clearLocalRecovery(job.ID)
	return receipt, err
}

func (c *Client) finishRecoveredBatch(job sftpLocalRecovery, receipt sftpBatchUploadReceipt, err error) (TransferResult, error) {
	if err != nil && len(receipt.Batch.Items) == 0 {
		return TransferResult{}, err
	}
	if receipt.Bytes != job.Bytes || receipt.Digest != job.Lease.Digest || len(receipt.Batch.Items) != len(job.UploadMembers) {
		return TransferResult{}, ErrProtocol
	}
	seen := make(map[string]bool, len(receipt.Batch.Items))
	for _, item := range receipt.Batch.Items {
		member := item.Member
		if member == "" {
			member = item.Name
		}
		if !slices.Contains(job.UploadMembers, member) || seen[member] ||
			item.Path != "" && item.Path != path.Join(job.Directory, member) {
			return TransferResult{}, ErrProtocol
		}
		seen[member] = true
		if item.Problem != "" {
			err = errors.Join(err, errors.New(item.Problem))
		}
	}
	c.clearLocalRecovery(job.ID)
	return TransferResult{Name: job.Name, Bytes: job.Bytes, Digest: job.Lease.Digest}, err
}

type recoveryDownloadWriter struct {
	client *Client
	job    sftpLocalRecovery
	file   *os.File
	digest hash.Hash
	offset int64
}

func (w *recoveryDownloadWriter) WriteAt(data []byte, offset int64) (int, error) {
	if offset != w.offset {
		return 0, ErrProtocol
	}
	count, err := w.file.WriteAt(data, offset)
	_, _ = w.digest.Write(data[:count])
	w.offset += int64(count)
	if err == nil && w.offset-w.job.Confirmed >= w.job.Policy.CheckpointBytes {
		err = w.checkpoint()
	}
	return count, err
}

func (w *recoveryDownloadWriter) checkpoint() error {
	if err := w.file.Sync(); err != nil {
		return err
	}
	w.job.Confirmed = w.offset
	w.job.PrefixSHA = hex.EncodeToString(w.digest.Sum(nil))
	return w.client.writeLocalCheckpoint(context.Background(), w.job)
}

func (c *Client) continueRecoveredDownload(ctx context.Context, workspace Workspace, job sftpLocalRecovery, endpoint sftpEndpoint,
	progress func(int64, int64)) (TransferResult, error) {
	result, err := c.fetchRecoveredWire(ctx, workspace, job, endpoint)
	if err != nil {
		return TransferResult{}, err
	}
	saved, err := c.publishRecoveredDownload(ctx, job, result)
	err = errors.Join(err, result.Close())
	if err != nil {
		return saved, err
	}
	c.clearLocalRecovery(job.ID)
	c.cancelSFTP(workspace, job.ID)
	if progress != nil {
		progress(job.Bytes, job.Bytes)
	}
	return saved, nil
}

func (c *Client) fetchRecoveredWire(ctx context.Context, workspace Workspace, job sftpLocalRecovery, endpoint sftpEndpoint) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(c.recoveryDirectory(job.ID), "wire"), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	writer := recoveryDownloadWriter{client: c, job: job, file: file, digest: sha256.New(), offset: job.Confirmed}
	if _, err := io.CopyN(writer.digest, file, job.Confirmed); err != nil ||
		hex.EncodeToString(writer.digest.Sum(nil)) != job.PrefixSHA {
		_ = file.Close()
		return nil, errors.Join(ErrStale, err)
	}
	if err := file.Truncate(job.Confirmed); err != nil {
		_ = file.Close()
		return nil, err
	}
	if job.Confirmed != job.wireSize() {
		err = endpoint.download(ctx, &writer, writer.offset, job.wireSize())
	}
	if saveErr := writer.checkpoint(); err != nil || saveErr != nil {
		_ = file.Close()
		c.pauseRecovery(workspace, job.ID)
		return nil, errors.Join(err, saveErr)
	}
	return file, nil
}

func (c *Client) publishRecoveredDownload(ctx context.Context, job sftpLocalRecovery, wire *os.File) (TransferResult, error) {
	target, err := library.OpenTransferDestination(job.LocalFolder)
	if err != nil {
		return TransferResult{}, err
	}
	defer target.Close()
	if job.Batch {
		items, err := c.recoveredBatchItems(ctx, job, target, wire)
		if err != nil {
			return TransferResult{}, err
		}
		for _, item := range items {
			if item.Problem != "" {
				err = errors.Join(err, errors.New(item.Problem))
			}
		}
		return TransferResult{Name: job.Name, Path: job.LocalFolder, Bytes: job.Bytes, Digest: job.Lease.Digest}, err
	}
	parent := path.Dir(job.LocalPath)
	if parent == "." {
		parent = ""
	}
	id, err := target.DirectoryIdentity(parent)
	if err != nil || id != job.ParentIdentity {
		return TransferResult{}, errors.Join(ErrStale, err)
	}
	decode := func(output *os.File) error { return decodeRecoveredWire(ctx, job, wire, output) }
	var saved string
	if job.Tree {
		err = withTransferArchive(func(archive *os.File) error {
			if err := decode(archive); err != nil {
				return err
			}
			if _, err := archive.Seek(0, io.SeekStart); err != nil {
				return err
			}
			currentPath := filepath.Join(job.LocalFolder, filepath.FromSlash(job.LocalPath))
			existing, err := library.CaptureImportSource(currentPath)
			if err == nil && existing.IsDirectory() {
				local, err := existing.FingerprintTransfer(ctx, nil)
				if err != nil {
					return err
				}
				wanted, err := library.FingerprintTransferArchive(ctx, archive)
				if err != nil || wanted != local {
					return errors.Join(ErrTransferConflict, err)
				}
				return nil
			}
			return target.CreateArchive(ctx, job.LocalPath, job.ParentIdentity, archive)
		})
		if err == nil {
			saved = job.LocalPath
		}
	} else if current, err := target.Fingerprint(ctx, job.LocalPath); err == nil && current.Exists &&
		!current.Directory && current.SHA256 == job.Lease.Digest {
		saved = job.LocalPath
	} else if job.TargetDigest != "" {
		saved, err = target.ReplaceFile(ctx, job.LocalPath, job.ParentIdentity, job.TargetDigest, job.Lease.Digest, decode)
	} else {
		saved, err = target.CreateFile(ctx, job.LocalPath, job.ParentIdentity, job.KeepBoth, decode)
	}
	if saved == "" {
		return TransferResult{}, err
	}
	return TransferResult{Name: filepath.Base(saved), Path: filepath.Join(job.LocalFolder, filepath.FromSlash(saved)),
		Bytes: job.Bytes, Digest: job.Lease.Digest}, err
}

func (c *Client) recoveredBatchItems(ctx context.Context, job sftpLocalRecovery, destination *library.TransferDestination,
	wire *os.File) (map[string]SFTPBatchReceipt, error) {
	expected := make(map[string]library.TransferFingerprint, len(job.DownloadItems))
	targets := make(map[string]SFTPDownloadBatchItem, len(job.DownloadItems))
	for _, item := range job.DownloadItems {
		member := item.Entry.Path
		if job.Directory != "" {
			var ok bool
			member, ok = strings.CutPrefix(member, job.Directory+"/")
			if !ok {
				return nil, ErrProtocol
			}
		}
		expected[member], targets[member] = item.Fingerprint, item
	}
	var result map[string]SFTPBatchReceipt
	err := withTransferArchive(func(archive *os.File) error {
		if err := decodeRecoveredWire(ctx, job, wire, archive); err != nil {
			return err
		}
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return err
		}
		sections, err := verifySFTPDownloadArchive(ctx, archive, expected)
		if err != nil {
			return err
		}
		result = make(map[string]SFTPBatchReceipt, len(sections))
		for _, section := range sections {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := targets[section.name]
			receipt := SFTPBatchReceipt{TransferResult: TransferResult{Name: item.Entry.Name, Bytes: section.size, Digest: item.Fingerprint.SHA256}}
			parent := path.Dir(item.Destination)
			if parent == "." {
				parent = ""
			}
			identity, parentErr := destination.DirectoryIdentity(parent)
			if parentErr != nil || identity != item.DirectoryIdentity {
				receipt.Problem = ErrStale.Error()
				result[item.Destination] = receipt
				continue
			}
			current, err := destination.Fingerprint(ctx, item.Destination)
			if err == nil && current == item.Fingerprint {
				receipt.Path = item.Destination
			} else {
				write := func(output *os.File) error {
					return library.CopyTransferPayload(ctx, output,
						io.NewSectionReader(archive, section.offset, section.size), section.size, false)
				}
				if item.TargetDigest != "" {
					receipt.Path, err = destination.ReplaceFile(ctx, item.Destination, item.DirectoryIdentity,
						item.TargetDigest, item.Fingerprint.SHA256, write)
				} else {
					receipt.Path, err = destination.CreateFile(ctx, item.Destination, item.DirectoryIdentity, false, write)
				}
				if err != nil {
					receipt.Problem = err.Error()
				}
			}
			result[item.Destination] = receipt
		}
		return nil
	})
	return result, err
}

func decodeRecoveredWire(ctx context.Context, job sftpLocalRecovery, wire *os.File, output io.Writer) error {
	digest := sha256.New()
	if err := library.CopyTransferPayload(ctx, io.MultiWriter(output, digest), io.NewSectionReader(wire, 0, job.wireSize()),
		job.Bytes, job.Lease.GzipBytes > 0); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != job.Lease.Digest {
		return ErrStale
	}
	return nil
}
