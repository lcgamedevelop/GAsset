package automation

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"golang.org/x/crypto/ssh"
)

const sftpRecoveryVersion = 1
const sftpRecoveryLifetime = 24 * time.Hour

type sftpReadProof struct {
	Path   string
	Digest string
	Tree   bool
}

type sftpRecoveryRecord struct {
	Version                                        int
	ID, Server, Account, Grant, Workspace, ToolKey string
	Expires                                        time.Time
	Receipt                                        downloadReceipt
	Policy                                         library.TransferPolicy
	Root, Directory, DirectoryID                   string
	Upload, Tree, Batch, KeepBoth                  bool
	GzipBytes                                      int64
	Confirmed                                      int64
	PrefixSHA                                      string
	HashState                                      []byte
	TargetSHA                                      string
	Members                                        []sftpBatchUploadMember
	Reads                                          []sftpReadProof
	MoveSource                                     *library.Entry
	MoveProof                                      string
}

func (r sftpRecoveryRecord) wireSize() int64 {
	if r.GzipBytes > 0 {
		return r.GzipBytes
	}
	return r.Receipt.Bytes
}

type sftpResumeRequest struct {
	transferID
	sftpToolKey
	Offset int64  `json:"next_offset,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type sftpResumeReply struct {
	sftpTransferReply
	Upload bool   `json:"upload"`
	Next   int64  `json:"next_offset"`
	SHA256 string `json:"prefix_sha256"`
}

func (b *transferBroker) recoveryDirectory(id string) string {
	return filepath.Join(b.stateDirectory, "sftp-recovery", id)
}

func (b *transferBroker) readSFTPRecovery(id string, identity remoteIdentity) (sftpRecoveryRecord, error) {
	if !validSyncPlanID(id) {
		return sftpRecoveryRecord{}, errInvalidLease
	}
	file := filepath.Join(b.recoveryDirectory(id), "checkpoint.json")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return sftpRecoveryRecord{}, errInvalidLease
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return sftpRecoveryRecord{}, err
	}
	var record sftpRecoveryRecord
	if json.Unmarshal(data, &record) != nil || record.Version != sftpRecoveryVersion ||
		record.ID != id || record.Receipt.ID != id || !record.Expires.After(time.Now()) ||
		record.Workspace != b.session.Workspace.ID || record.Server != identity.server ||
		record.Account != identity.account || record.Grant != identity.grantRevision() ||
		record.Policy.Validate() != nil || record.Confirmed < 0 || record.Confirmed > record.wireSize() {
		return sftpRecoveryRecord{}, errInvalidLease
	}
	return record, nil
}

func syncSFTPRecoveryDirectory(directory string) error {
	folder, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}

func writeSFTPRecovery(ctx context.Context, directory string, record sftpRecoveryRecord) error {
	if err := library.ReplaceFileContext(ctx, filepath.Join(directory, "checkpoint.json"),
		func(file *os.File) error { return json.NewEncoder(file).Encode(record) }); err != nil {
		return err
	}
	return syncSFTPRecoveryDirectory(directory)
}

func sftpPrefix(ctx context.Context, input io.Reader, output io.Writer, size int64) (string, error) {
	hash := sha256.New()
	if output != nil {
		output = io.MultiWriter(output, hash)
	} else {
		output = hash
	}
	for remaining := size; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		count, err := io.CopyN(output, input, min(remaining, 1<<20))
		if err != nil {
			return "", err
		}
		remaining -= count
	}
	return hex.EncodeToString(hash.Sum(nil)), ctx.Err()
}

func (b *transferBroker) prepareSFTPRecovery(ctx context.Context, l *transferLease, identity remoteIdentity,
	receipt downloadReceipt, upload, batch bool) error {
	record := sftpRecoveryRecord{Version: sftpRecoveryVersion, ID: receipt.ID, Server: identity.server,
		Account: identity.account, Grant: identity.grantRevision(), Workspace: b.session.Workspace.ID,
		ToolKey: l.sftp.lease.ToolKey, Expires: time.Now().Add(sftpRecoveryLifetime), Receipt: receipt,
		Policy: l.policy, Root: l.rootID, Directory: l.directory, Upload: upload,
		Tree: l.downloadTree || l.uploadTree, Batch: batch, KeepBoth: l.keepBoth, GzipBytes: l.sftp.wireSize,
		TargetSHA: l.targetDigest, Members: l.resumeMembers, MoveSource: l.sftp.moveSource, MoveProof: l.sftp.moveDigest}
	if upload {
		id, err := l.target.StableIdentity()
		if err != nil {
			return err
		}
		record.DirectoryID = id
	} else {
		base := l.directory
		if !l.downloadTree {
			base, _ = path.Split(l.directory)
			base = path.Clean(base)
			if base == "." {
				base = ""
			}
		}
		if l.downloadTree && len(l.readProofs) == 0 {
			archive, err := os.Open(l.stage)
			if err != nil {
				return err
			}
			proof, readErr := library.FingerprintTransferArchive(ctx, archive)
			if err := errors.Join(readErr, archive.Close()); err != nil {
				return err
			}
			l.readProofs = []sftpReadProof{{Path: l.directory, Digest: proof.SHA256, Tree: true}}
		}
		if !l.downloadTree {
			l.readProofs = []sftpReadProof{{Path: l.directory, Digest: receipt.SHA256}}
		}
		record.Reads = l.readProofs
		target, err := b.session.CaptureTransferTarget(ctx, l.rootID, base)
		if err != nil {
			return err
		}
		record.DirectoryID, err = target.StableIdentity()
		if err != nil {
			return err
		}
	}
	root := filepath.Dir(b.recoveryDirectory(receipt.ID))
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if err := b.reserveSFTPRecovery(root, record); err != nil {
		return err
	}
	directory := b.recoveryDirectory(receipt.ID)
	saved := false
	defer func() {
		if !saved {
			_ = os.RemoveAll(directory)
		}
	}()
	empty := sha256.Sum256(nil)
	record.PrefixSHA = hex.EncodeToString(empty[:])
	if !upload {
		file := l.sftp.host.payload(l.sftp.lease.Slot)
		wire := filepath.Join(directory, "wire")
		if err := os.Link(file, wire); err != nil {
			input, err := os.Open(file)
			if err != nil {
				return err
			}
			writeErr := library.ReplaceFileContext(ctx, wire, func(output *os.File) error {
				_, err := sftpPrefix(ctx, input, output, record.wireSize())
				return err
			})
			if err := errors.Join(writeErr, input.Close()); err != nil {
				return err
			}
		}
	}
	if err := writeSFTPRecovery(ctx, directory, record); err != nil {
		return err
	}
	if err := syncSFTPRecoveryDirectory(root); err != nil {
		return err
	}
	l.recovery, l.recoveryPath = &record, directory
	saved = true
	return nil
}

func (b *transferBroker) reserveSFTPRecovery(root string, pending sftpRecoveryRecord) error {
	b.recoveryMu.Lock()
	defer b.recoveryMu.Unlock()
	items, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	count := 0
	remaining := 4 * max(pending.Policy.FileMaxBytes, pending.Policy.ArchiveMaxBytes)
	for _, item := range items {
		if !item.IsDir() || !validSyncPlanID(item.Name()) {
			continue
		}
		dir := filepath.Join(root, item.Name())
		data, err := os.ReadFile(filepath.Join(dir, "checkpoint.json"))
		if errors.Is(err, os.ErrNotExist) {
			info, err := item.Info()
			if err == nil && time.Since(info.ModTime()) > sftpRecoveryLifetime {
				_ = os.RemoveAll(dir)
			}
			count++
			continue
		}
		var record sftpRecoveryRecord
		if err != nil || json.Unmarshal(data, &record) != nil {
			return errors.New("invalid persisted SFTP checkpoint")
		}
		if !record.Expires.After(time.Now()) {
			_ = os.RemoveAll(dir)
			continue
		}
		if record.Workspace == pending.Workspace && record.Account == pending.Account {
			count++
			remaining -= record.wireSize()
		}
	}
	if count >= transferMaxLeases || remaining < pending.wireSize() {
		return errors.New("resource_exhausted")
	}
	return os.Mkdir(filepath.Join(root, pending.ID), 0o700)
}

func (l *transferLease) saveSFTPPrefix(ctx context.Context, input *os.File, size int64) (string, error) {
	if l.recovery == nil {
		return sftpPrefix(ctx, input, nil, size)
	}
	record := *l.recovery
	if size < record.Confirmed {
		return "", library.ErrSourceRevision
	}
	if record.Confirmed > 0 {
		old, err := sftpPrefix(ctx, io.NewSectionReader(input, 0, record.Confirmed), nil, record.Confirmed)
		if err != nil || old != record.PrefixSHA {
			return "", errors.Join(library.ErrSourceRevision, err)
		}
	}
	if size != record.Confirmed {
		wire := filepath.Join(l.recoveryPath, "wire")
		err := library.ReplaceFileContext(ctx, wire, func(output *os.File) error {
			digest, err := sftpPrefix(ctx, io.NewSectionReader(input, 0, size), output, size)
			record.PrefixSHA = digest
			return err
		})
		if err != nil {
			return "", err
		}
		record.HashState = nil
	}
	record.Confirmed = size
	record.Expires = time.Now().Add(sftpRecoveryLifetime)
	if err := writeSFTPRecovery(ctx, l.recoveryPath, record); err != nil {
		return "", err
	}
	l.recovery = &record
	return record.PrefixSHA, nil
}

type sftpConfirmRequest struct {
	transferID
	Next   int64  `json:"next_offset"`
	SHA256 string `json:"sha256"`
}

// confirmSFTPPrefix copies only bytes acknowledged by the client. The active
// SFTP handle can keep sending bytes after this independent MCP checkpoint.
func (l *transferLease) confirmSFTPPrefix(ctx context.Context, request sftpConfirmRequest) (sftpCheckpoint, error) {
	if l.sftp == nil || !l.sftp.lease.Upload || l.sealedSFTP || l.recovery == nil {
		return sftpCheckpoint{}, errInvalidLease
	}
	record := *l.recovery
	if request.Next < record.Confirmed || request.Next > record.wireSize() {
		return sftpCheckpoint{}, errors.New("invalid_request")
	}
	if request.Next == record.Confirmed {
		if request.SHA256 != record.PrefixSHA {
			return sftpCheckpoint{}, library.ErrSourceRevision
		}
		return sftpCheckpoint{Next: record.Confirmed, SHA256: record.PrefixSHA}, nil
	}
	input, size, err := openSFTPPayload(l.sftp.host.payload(l.sftp.lease.Slot), record.wireSize())
	if err != nil || size < request.Next {
		if input != nil {
			_ = input.Close()
		}
		return sftpCheckpoint{}, errors.Join(library.ErrSourceRevision, err)
	}
	defer input.Close()
	wire, err := os.OpenFile(filepath.Join(l.recoveryPath, "wire"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return sftpCheckpoint{}, err
	}
	defer wire.Close()
	info, err := wire.Stat()
	if err != nil || info.Size() < record.Confirmed {
		return sftpCheckpoint{}, errors.Join(library.ErrSourceRevision, err)
	}
	if err := wire.Truncate(record.Confirmed); err != nil {
		return sftpCheckpoint{}, err
	}
	hash := sha256.New()
	if restore, ok := hash.(encoding.BinaryUnmarshaler); ok && len(record.HashState) != 0 {
		if err := restore.UnmarshalBinary(record.HashState); err != nil {
			return sftpCheckpoint{}, err
		}
	} else if _, err := io.CopyN(hash, wire, record.Confirmed); err != nil {
		return sftpCheckpoint{}, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != record.PrefixSHA {
		return sftpCheckpoint{}, library.ErrSourceRevision
	}
	count := request.Next - record.Confirmed
	reader := io.NewSectionReader(input, record.Confirmed, count)
	writer := io.MultiWriter(io.NewOffsetWriter(wire, record.Confirmed), hash)
	if err := library.CopyTransferPayload(ctx, writer, reader, count, false); err != nil {
		return sftpCheckpoint{}, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != request.SHA256 {
		return sftpCheckpoint{}, library.ErrSourceRevision
	}
	if err := wire.Sync(); err != nil {
		return sftpCheckpoint{}, err
	}
	record.Confirmed, record.PrefixSHA = request.Next, request.SHA256
	record.Expires = time.Now().Add(sftpRecoveryLifetime)
	if state, ok := hash.(encoding.BinaryMarshaler); ok {
		record.HashState, err = state.MarshalBinary()
		if err != nil {
			return sftpCheckpoint{}, err
		}
	}
	if err := writeSFTPRecovery(ctx, l.recoveryPath, record); err != nil {
		return sftpCheckpoint{}, err
	}
	l.recovery = &record
	return sftpCheckpoint{Next: record.Confirmed, SHA256: record.PrefixSHA}, l.renewSFTPAdmission(ctx)
}

func (b *transferBroker) restoreSFTP(ctx context.Context, host *SFTPHost, identity remoteIdentity, req sftpResumeRequest) (sftpResumeReply, error) {
	record, err := b.readSFTPRecovery(req.ID, identity)
	if err != nil {
		return sftpResumeReply{}, err
	}
	key, err := parseSFTPToolPublicKey(req.PublicKey)
	if err != nil || ssh.FingerprintSHA256(key) != record.ToolKey {
		return sftpResumeReply{}, errors.New("permission_denied")
	}
	if record.Upload {
		if _, err := b.session.CommandReceipt(ctx, req.ID); !errors.Is(err, library.ErrCommandMissing) {
			return sftpResumeReply{}, errors.New("invalid_state")
		}
	}
	if !b.claimSFTPResume(req.ID) {
		return sftpResumeReply{}, errors.New("resource_exhausted")
	}
	defer b.releaseSFTPResume(req.ID)
	if err := b.detachSFTP(req.ID); err != nil {
		return sftpResumeReply{}, err
	}
	record, err = b.readSFTPRecovery(req.ID, identity)
	if err != nil {
		return sftpResumeReply{}, err
	}
	ctx = library.WithTransferPolicy(ctx, record.Policy)
	directory := record.Directory
	if !record.Upload && !record.Tree {
		directory = path.Dir(directory)
		if directory == "." {
			directory = ""
		}
	}
	if !b.permits(record.Root, directory) {
		return sftpResumeReply{}, errors.New("permission_denied")
	}
	target, err := b.session.CaptureTransferTarget(ctx, record.Root, directory)
	if err != nil {
		return sftpResumeReply{}, err
	}
	targetID, err := target.StableIdentity()
	if err != nil || targetID != record.DirectoryID {
		return sftpResumeReply{}, library.ErrSourceRevision
	}
	if record.Upload && record.TargetSHA != "" {
		current, err := b.session.FingerprintTransferTarget(ctx, record.Root, directory, record.Receipt.Name, nil)
		if err != nil || current.Directory || current.SHA256 != record.TargetSHA {
			return sftpResumeReply{}, library.ErrSourceRevision
		}
	}
	if !record.Upload {
		for _, proof := range record.Reads {
			parent := path.Dir(proof.Path)
			if parent == "." {
				parent = ""
			}
			if !b.permits(record.Root, proof.Path) {
				return sftpResumeReply{}, errors.New("permission_denied")
			}
			current, err := b.session.FingerprintTransferTarget(ctx, record.Root, parent, path.Base(proof.Path), func(relative string) bool {
				return b.permits(record.Root, path.Join(proof.Path, relative))
			})
			if err != nil || current.Directory != proof.Tree || current.SHA256 != proof.Digest {
				return sftpResumeReply{}, library.ErrSourceRevision
			}
		}
	}
	l := &transferLease{rootID: record.Root, directory: record.Directory, target: target, size: record.Receipt.Bytes,
		digest: record.Receipt.SHA256, policy: record.Policy, charge: record.Receipt.Bytes,
		downloadTree: !record.Upload && record.Tree, uploadTree: record.Upload && record.Tree,
		keepBoth: record.KeepBoth, targetDigest: record.TargetSHA, recovery: &record, recoveryPath: b.recoveryDirectory(req.ID)}
	if record.Upload {
		l.stage, err = b.createStage(record.Receipt.Name)
		if err != nil {
			return sftpResumeReply{}, err
		}
		if len(record.Members) != 0 {
			l.batchTargets, err = b.prepareSFTPBatchTargets(ctx, sftpUploadRequest{
				beginUploadRequest: beginUploadRequest{Root: record.Root, Directory: record.Directory}, Members: record.Members,
			})
		}
		if err != nil {
			_ = l.removeStage()
			return sftpResumeReply{}, err
		}
	}
	slot, err := host.reserve()
	if err != nil {
		_ = l.removeStage()
		return sftpResumeReply{}, err
	}
	l.sftp = &sftpTransfer{host: host, lease: sftpSlotLease{Slot: slot, TransferID: req.ID, Account: identity.account,
		Upload: record.Upload, Authority: ssh.FingerprintSHA256(host.ca.PublicKey()), ToolKey: record.ToolKey},
		wireSize: record.GzipBytes, moveSource: record.MoveSource, moveDigest: record.MoveProof, batch: record.Batch && record.Upload}
	active := false
	defer func() {
		if !active {
			_ = l.discard()
		}
	}()
	next, digest, err := l.seedSFTPSlot(ctx, req)
	if err != nil {
		return sftpResumeReply{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := b.saveTransfer(req.ID, l); err != nil {
		return sftpResumeReply{}, err
	}
	if err := l.renewSFTPAdmission(ctx); err != nil {
		l.closed = true
		b.forget(req.ID, l)
		return sftpResumeReply{}, err
	}
	active = true
	return sftpResumeReply{sftpTransferReply: sftpTransferReply{
		downloadReceipt: record.Receipt, Address: host.settings.Address, HostKey: host.settings.HostKey,
		Slot: slot, GzipBytes: record.GzipBytes, Resumable: true},
		Upload: record.Upload, Next: next, SHA256: digest}, nil
}

func (l *transferLease) seedSFTPSlot(ctx context.Context, req sftpResumeRequest) (int64, string, error) {
	record := l.recovery
	limit, next, digest := record.Confirmed, record.Confirmed, record.PrefixSHA
	mode := os.FileMode(0o660)
	if !record.Upload {
		limit, next, mode = record.wireSize(), req.Offset, 0o640
		if next < 0 || next > limit {
			return 0, "", errors.New("invalid_request")
		}
	}
	file, err := os.OpenFile(l.sftp.host.payload(l.sftp.lease.Slot), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	if limit > 0 {
		wire, err := os.Open(filepath.Join(l.recoveryPath, "wire"))
		if err != nil {
			return 0, "", err
		}
		defer wire.Close()
		if _, err := sftpPrefix(ctx, wire, file, limit); err != nil {
			return 0, "", err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return 0, "", err
		}
	}
	actual, err := sftpPrefix(ctx, file, nil, next)
	if err != nil || record.Upload && actual != digest || !record.Upload && next > 0 && actual != req.SHA256 {
		return 0, "", errors.Join(library.ErrSourceRevision, err)
	}
	return next, actual, errors.Join(file.Sync(), file.Chmod(mode), file.Close())
}

func (b *transferBroker) detachSFTP(id string) error {
	b.mu.Lock()
	l := b.entries[id]
	b.mu.Unlock()
	if l == nil {
		return nil
	}
	l.mu.Lock()
	err := l.discard()
	l.mu.Unlock()
	if err == nil {
		b.forget(id, l)
	}
	return err
}

func (b *transferBroker) claimSFTPResume(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.recovering[id] {
		return false
	}
	b.recovering[id] = true
	return true
}

func (b *transferBroker) releaseSFTPResume(id string) {
	b.mu.Lock()
	delete(b.recovering, id)
	b.mu.Unlock()
}
