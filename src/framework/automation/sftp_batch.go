package automation

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type sftpBatchReceipt struct {
	Name               string            `json:"name"`
	Member             string            `json:"member,omitempty"`
	Path               string            `json:"path,omitempty"`
	OperationID        library.UndoToken `json:"operation_id,omitempty"`
	UndoToken          library.UndoToken `json:"undo_token,omitempty"`
	PublicationPending bool              `json:"publication_pending,omitempty"`
	Problem            string            `json:"problem,omitempty"`
}

type sftpBatchUploadMember struct {
	Path         string `json:"path"`
	ParentID     string `json:"directory_identity"`
	TargetSHA256 string `json:"target_sha256,omitempty"`
}

type sftpBatchTarget struct {
	target library.ImportTarget
	digest string
}

func (b *transferBroker) prepareSFTPBatchTargets(ctx context.Context, req sftpUploadRequest) (map[string]sftpBatchTarget, error) {
	policy, _ := library.ActiveTransferPolicy(ctx)
	if !b.permits(req.Root, req.Directory) || len(req.Members) < policy.SmallBatchMinFiles ||
		len(req.Members) > policy.SmallBatchMaxFiles {
		return nil, errors.New("invalid small-file upload batch")
	}
	type directoryTarget struct {
		id     string
		target library.ImportTarget
	}
	targets := make(map[string]sftpBatchTarget, len(req.Members))
	directories := make(map[string]directoryTarget)
	pathBytes := 0
	for _, member := range req.Members {
		pathBytes += len(member.Path)
		if pathBytes > library.TransferSmallBatchPathBytes || member.ParentID == "" || !validSFTPBatchMember(member.Path) ||
			!b.permits(req.Root, path.Join(req.Directory, member.Path)) {
			return nil, errors.New("invalid small-file upload member")
		}
		if _, ok := targets[member.Path]; ok {
			return nil, errors.New("duplicate small-file upload member")
		}
		if member.TargetSHA256 != "" {
			digest, err := hex.DecodeString(member.TargetSHA256)
			if err != nil || len(digest) != sha256.Size {
				return nil, errors.New("invalid small-file replacement target digest")
			}
		}
		directory := path.Join(req.Directory, path.Dir(member.Path))
		if directory == "." {
			directory = ""
		}
		pinned, exists := directories[directory]
		if !exists {
			target, err := b.session.CaptureTransferTarget(ctx, req.Root, directory)
			if err != nil {
				return nil, err
			}
			id, err := target.StableIdentity()
			if err != nil {
				return nil, err
			}
			pinned = directoryTarget{id, target}
			directories[directory] = pinned
		}
		if pinned.id != member.ParentID {
			return nil, library.ErrSourceRevision
		}
		targets[member.Path] = sftpBatchTarget{pinned.target, member.TargetSHA256}
	}
	return targets, nil
}

func validSFTPBatchMember(name string) bool {
	return name != "" && library.ValidTransferPath(name)
}

type sftpBatchResult struct {
	Items []sftpBatchReceipt `json:"items"`
}

type sftpBatchDownloadRequest struct {
	Root      string `json:"root_id"`
	Directory string `json:"directory"`
	Items     []struct {
		Name     string `json:"name"`
		AssetID  int64  `json:"asset_id"`
		Revision string `json:"revision"`
	} `json:"items"`
	sftpToolKey
}

func (b *transferBroker) prepareSFTPDownloadBatch(ctx context.Context, req sftpBatchDownloadRequest) (downloadReceipt, error) {
	policy, _ := library.ActiveTransferPolicy(ctx)
	if !b.permits(req.Root, req.Directory) || len(req.Items) < policy.SmallBatchMinFiles ||
		len(req.Items) > policy.SmallBatchMaxFiles {
		return downloadReceipt{}, errors.New("invalid small-file download batch")
	}
	if err := b.take(ctx); err != nil {
		return downloadReceipt{}, err
	}
	defer func() { <-b.active }()
	stage, err := b.createStage("batch")
	if err != nil {
		return downloadReceipt{}, err
	}
	lease := &transferLease{stage: stage, downloadTree: true, policy: policy, rootID: req.Root, directory: req.Directory}
	owned := false
	defer func() {
		if !owned {
			_ = lease.removeStage()
		}
	}()
	file, err := os.OpenFile(stage, os.O_WRONLY, 0)
	if err != nil {
		return downloadReceipt{}, err
	}
	defer file.Close()
	digest := sha256.New()
	archive := tar.NewWriter(library.LimitTransferArchive(io.MultiWriter(file, digest), policy.BatchArchiveLimit()))
	seen := make(map[string]bool, len(req.Items))
	pathBytes := 0
	for _, item := range req.Items {
		relative := path.Join(req.Directory, item.Name)
		pathBytes += len(item.Name)
		if pathBytes > library.TransferSmallBatchPathBytes || !validSFTPBatchMember(item.Name) || seen[item.Name] || !b.permits(req.Root, relative) {
			return downloadReceipt{}, errors.New("permission_denied")
		}
		seen[item.Name] = true
		entry, err := b.session.Catalog.Find(ctx, item.AssetID)
		if err != nil || entry.RootID != req.Root || entry.Relative != relative || entry.Directory || revisionOf(entry) != item.Revision {
			return downloadReceipt{}, library.ErrSourceRevision
		}
		source, err := b.session.CaptureTransferSource(ctx, req.Root, relative, policy.SmallFileMaxBytes)
		if err != nil {
			return downloadReceipt{}, err
		}
		if err := archive.WriteHeader(&tar.Header{Name: item.Name, Typeflag: tar.TypeReg, Mode: 0o600, Size: source.Size()}); err != nil {
			return downloadReceipt{}, err
		}
		content := make([]byte, source.Size())
		if err := source.ReadRange(ctx, 0, content); err != nil {
			return downloadReceipt{}, err
		}
		if _, err := archive.Write(content); err != nil {
			return downloadReceipt{}, err
		}
		hash := sha256.Sum256(content)
		lease.readProofs = append(lease.readProofs, sftpReadProof{Path: relative, Digest: hex.EncodeToString(hash[:])})
	}
	if err := archive.Close(); err != nil {
		return downloadReceipt{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return downloadReceipt{}, err
	}
	if err := file.Close(); err != nil {
		return downloadReceipt{}, err
	}
	lease.size, lease.charge = info.Size(), info.Size()
	id, err := b.save(lease)
	if err != nil {
		return downloadReceipt{}, err
	}
	owned = true
	return downloadReceipt{id, "batch", info.Size(), hex.EncodeToString(digest.Sum(nil))}, nil
}

func (b *transferBroker) publishSFTPBatch(ctx context.Context, lease *transferLease, file *os.File) (uploadReceipt, error) {
	policy, _ := library.ActiveTransferPolicy(ctx)
	stage, err := os.MkdirTemp(filepath.Dir(lease.stage), "members-")
	if err != nil {
		return uploadReceipt{}, err
	}
	defer os.RemoveAll(stage)
	root, err := os.OpenRoot(stage)
	if err != nil {
		return uploadReceipt{}, err
	}
	defer root.Close()
	archive := tar.NewReader(io.NewSectionReader(file, 0, lease.size))
	members := make([]string, 0, policy.SmallBatchMaxFiles)
	pathBytes := 0
	for {
		if err := ctx.Err(); err != nil {
			return uploadReceipt{}, err
		}
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return uploadReceipt{}, err
		}
		pathBytes += len(header.Name)
		if !validSFTPBatchMember(header.Name) || pathBytes > library.TransferSmallBatchPathBytes ||
			len(members) >= policy.SmallBatchMaxFiles || header.Typeflag != tar.TypeReg ||
			header.Size < 0 || header.Size > policy.SmallFileMaxBytes ||
			!b.permits(lease.rootID, path.Join(lease.directory, header.Name)) {
			return uploadReceipt{}, errors.New("invalid small-file batch contents")
		}
		if lease.batchTargets == nil {
			if !library.ValidName(header.Name) {
				return uploadReceipt{}, errors.New("legacy small-file batches require one directory")
			}
		} else if _, found := lease.batchTargets[header.Name]; !found {
			return uploadReceipt{}, errors.New("small-file transfer does not match its manifest")
		}
		native := filepath.FromSlash(header.Name)
		if err := root.MkdirAll(filepath.Dir(native), 0o700); err != nil {
			return uploadReceipt{}, err
		}
		member, err := root.OpenFile(native, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return uploadReceipt{}, err
		}
		_, copyErr := io.CopyN(member, archive, header.Size)
		if err := errors.Join(copyErr, member.Close()); err != nil {
			return uploadReceipt{}, err
		}
		members = append(members, header.Name)
	}
	if len(members) < policy.SmallBatchMinFiles || lease.batchTargets != nil && len(members) != len(lease.batchTargets) {
		return uploadReceipt{}, errors.New("incomplete small-file transfer batch")
	}
	if err := file.Close(); err != nil {
		return uploadReceipt{}, err
	}
	if err := root.Close(); err != nil {
		return uploadReceipt{}, err
	}
	batch := &sftpBatchResult{Items: make([]sftpBatchReceipt, 0, len(members))}
	for _, member := range members {
		target, item := sftpBatchTarget{target: lease.target}, sftpBatchReceipt{Name: path.Base(member)}
		if lease.batchTargets != nil {
			target, item.Member = lease.batchTargets[member], member
		}
		source, err := library.CaptureImportSource(filepath.Join(stage, filepath.FromSlash(member)))
		var result library.Receipt
		if err == nil && target.digest != "" {
			var content library.TransferFingerprint
			content, err = source.FingerprintTransfer(ctx, nil)
			if err == nil {
				requestKey := lease.sftp.lease.TransferID + "\x00" + member
				result, err = b.files.ReplaceTransfer(ctx, source, target.target, target.digest, content.SHA256, requestKey)
			}
		} else if err == nil {
			result, err = b.files.Import(ctx, source, target.target, false)
		}
		item.OperationID, item.UndoToken = result.OperationID, result.UndoToken
		item.PublicationPending = result.PublicationPending
		if result.Path != "" {
			item.Path = path.Join(lease.directory, member)
		}
		if err != nil {
			item.Problem = "operation_failed"
			if errors.Is(err, library.ErrConflict) {
				item.Problem = "already_exists"
			} else if errors.Is(err, library.ErrSourceRevision) {
				item.Problem = "stale_handle"
			}
		}
		batch.Items = append(batch.Items, item)
	}
	receipt := uploadReceipt{Bytes: lease.size, SHA256: lease.digest, Batch: batch}
	lease.receipt = &receipt
	lease.touched = time.Now()
	lease.finishUpload()
	b.session.Refresh()
	return receipt, nil
}
