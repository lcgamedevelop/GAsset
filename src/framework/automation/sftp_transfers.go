package automation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/ssh"
)

type sftpTransfer struct {
	host       *SFTPHost
	lease      sftpSlotLease
	moveSource *library.Entry
	moveDigest string
	wireSize   int64
	batch      bool
}

type sftpToolKey struct {
	PublicKey      string `json:"public_key"`
	PolicyRevision string `json:"policy_revision,omitempty"`
}

type sftpCredential struct {
	Certificate string `json:"certificate"`
}

type sftpUploadRequest struct {
	beginUploadRequest
	sftpToolKey
	Tree         bool                    `json:"tree,omitempty"`
	GzipBytes    int64                   `json:"gzip_bytes,omitempty"`
	Batch        bool                    `json:"batch,omitempty"`
	Members      []sftpBatchUploadMember `json:"members,omitempty" jsonschema:"optional file paths and destination directory identities for an upload batch"`
	TargetSHA256 string                  `json:"target_sha256,omitempty" jsonschema:"expected current digest to replace a regular file in the pinned directory"`
}

type sftpDownloadRequest struct {
	downloadRequest
	sftpToolKey
	Tree     bool   `json:"tree,omitempty"`
	AssetID  int64  `json:"asset_id,omitempty"`
	Revision string `json:"revision,omitempty"`
	Move     bool   `json:"move,omitempty"`
	Compress bool   `json:"compress,omitempty"`
}

type sftpTransferReply struct {
	downloadReceipt
	Address   string `json:"ssh_address"`
	HostKey   string `json:"ssh_host_key"`
	Slot      string `json:"ssh_slot"`
	GzipBytes int64  `json:"gzip_bytes,omitempty"`
	Resumable bool   `json:"resumable,omitempty"`
}

type sftpCheckpoint struct {
	Next   int64  `json:"next_offset"`
	SHA256 string `json:"sha256"`
}

type sftpMoveReceipt struct {
	OperationID library.UndoToken `json:"operation_id,omitempty"`
	UndoToken   library.UndoToken `json:"undo_token,omitempty"`
}

const sftpCommitTool = transferPrefix + "sftp_upload_commit"
const sftpMoveTool = transferPrefix + "sftp_move_finalize"

type sftpPolicyStatus struct {
	library.TransferPolicy
	Revision string `json:"revision"`
}

func registerSFTPTransfers(server *mcp.Server, b *transferBroker, identity remoteIdentity, host *SFTPHost, writes bool) {
	transferTool(server, identity, "sftp_policy", "Read the effective SFTP transfer and comparison settings.",
		func(_ context.Context, _ struct{}) (sftpPolicyStatus, error) {
			policy := b.settings.policy()
			return sftpPolicyStatus{policy, policy.Revision()}, nil
		})
	transferTool(server, identity, "sftp_issue_credential", "Sign a GAsset SFTP tool public key for this account.",
		func(_ context.Context, req sftpToolKey) (sftpCredential, error) {
			cert, err := signSFTPToolKey(host.ca, identity.account, req.PublicKey, host.settings.ValidityDays, time.Now())
			if err != nil {
				return sftpCredential{}, err
			}
			return sftpCredential{Certificate: string(ssh.MarshalAuthorizedKey(cert))}, nil
		})
	transferTool(server, identity, "sftp_download_begin", "Stage a read-only SFTP file snapshot.",
		func(ctx context.Context, req sftpDownloadRequest) (sftpTransferReply, error) {
			ctx, err := b.transferContext(ctx, req.PolicyRevision)
			if err != nil {
				return sftpTransferReply{}, err
			}
			var moveSource *library.Entry
			var moveProof string
			if req.Move && (!writes || req.AssetID <= 0 || req.Revision == "") {
				return sftpTransferReply{}, errors.New("permission_denied")
			}
			if req.AssetID != 0 || req.Revision != "" {
				entry, err := b.session.Catalog.Find(ctx, req.AssetID)
				if err != nil || entry.RootID != req.Root || entry.Relative != req.Path ||
					entry.Directory != req.Tree || revisionOf(entry) != req.Revision {
					return sftpTransferReply{}, library.ErrSourceRevision
				}
				if req.Move {
					if !permitsRemoteMutation(b.session.Workspace, b.stateDirectory, entry) {
						return sftpTransferReply{}, errors.New("permission_denied")
					}
					moveSource = &entry
					source, err := b.session.CaptureIndexedImportSource(ctx, entry)
					if err != nil {
						return sftpTransferReply{}, err
					}
					moveProof, err = source.TransferProof(ctx)
					if err != nil {
						return sftpTransferReply{}, err
					}
				}
			}
			var receipt downloadReceipt
			if req.Tree {
				receipt, err = b.downloadDirectory(ctx, req.downloadRequest)
			} else {
				receipt, err = b.prepareDownload(ctx, req.downloadRequest, true)
			}
			if err != nil {
				return sftpTransferReply{}, err
			}
			return b.openSFTPSlot(ctx, host, identity, receipt, req.PublicKey, false, moveSource, moveProof, 0, req.Compress, false)
		})
	transferTool(server, identity, "sftp_cancel", "Retire the SFTP lease and discard the saved transfer.",
		func(_ context.Context, req transferID) (map[string]bool, error) {
			if !b.claimSFTPResume(req.ID) {
				return map[string]bool{"canceled": false}, nil
			}
			defer b.releaseSFTPResume(req.ID)
			if b.cancel(req.ID) {
				return map[string]bool{"canceled": true}, nil
			}
			b.mu.Lock()
			active := b.entries[req.ID] != nil
			b.mu.Unlock()
			if active {
				return map[string]bool{"canceled": false}, nil
			}
			if _, err := b.readSFTPRecovery(req.ID, identity); err != nil {
				return map[string]bool{"canceled": false}, nil
			}
			err := os.RemoveAll(b.recoveryDirectory(req.ID))
			return map[string]bool{"canceled": err == nil}, err
		})
	transferTool(server, identity, "sftp_resume", "Resume a confirmed SFTP prefix through a fresh slot.",
		func(ctx context.Context, req sftpResumeRequest) (sftpResumeReply, error) {
			if !writes {
				record, err := b.readSFTPRecovery(req.ID, identity)
				if err != nil || record.Upload || record.MoveSource != nil {
					return sftpResumeReply{}, errors.New("permission_denied")
				}
			}
			return b.restoreSFTP(ctx, host, identity, req)
		})
	transferTool(server, identity, "sftp_pause", "Checkpoint a transfer and release its current SSH slot.",
		func(ctx context.Context, req transferID) (sftpCheckpoint, error) {
			l, err := b.get(req.ID)
			if err != nil {
				return sftpCheckpoint{}, err
			}
			defer l.mu.Unlock()
			if l.sftp == nil || l.recovery == nil {
				return sftpCheckpoint{}, errInvalidLease
			}
			checkpoint := sftpCheckpoint{}
			if l.sftp.lease.Upload {
				checkpoint, err = l.checkpointSFTPUpload(ctx)
			}
			if err == nil {
				err = l.discard()
			}
			if err == nil {
				b.forget(req.ID, l)
			}
			return checkpoint, err
		})
	transferTool(server, identity, "sftp_download_resume", "Reauthorize the original SFTP download snapshot.",
		func(ctx context.Context, req transferID) (map[string]bool, error) {
			l, err := b.get(req.ID)
			if err != nil {
				return nil, err
			}
			defer l.mu.Unlock()
			if l.sftp == nil || l.sftp.lease.Upload {
				return nil, errInvalidLease
			}
			return map[string]bool{"ready": true}, l.renewSFTPAdmission(ctx)
		})
	transferTool(server, identity, "sftp_download_batch_begin", "Package a set of revision-pinned small files for one SFTP download.",
		func(ctx context.Context, req sftpBatchDownloadRequest) (sftpTransferReply, error) {
			ctx, err := b.transferContext(ctx, req.PolicyRevision)
			if err != nil {
				return sftpTransferReply{}, err
			}
			receipt, err := b.prepareSFTPDownloadBatch(ctx, req)
			if err != nil {
				return sftpTransferReply{}, err
			}
			return b.openSFTPSlot(ctx, host, identity, receipt, req.PublicKey, false, nil, "", 0, true, false)
		})
	transferTool(server, identity, "sftp_directory_identity", "Identify the physical directory to which a comparison is bound.",
		func(ctx context.Context, req struct {
			Root      string `json:"root_id"`
			Directory string `json:"directory"`
		}) (map[string]string, error) {
			if !b.permits(req.Root, req.Directory) {
				return nil, errors.New("permission_denied")
			}
			target, err := b.session.CaptureTransferTarget(ctx, req.Root, req.Directory)
			if err != nil {
				return nil, err
			}
			id, err := target.StableIdentity()
			return map[string]string{"directory_identity": id}, err
		})
	transferTool(server, identity, "sftp_compare_target", "Inspect file bytes or directory contents in the granted workspace.",
		func(ctx context.Context, req struct {
			Root           string `json:"root_id"`
			Directory      string `json:"directory"`
			Name           string `json:"name"`
			KindOnly       bool   `json:"kind_only,omitempty"`
			PolicyRevision string `json:"policy_revision,omitempty"`
		}) (library.TransferFingerprint, error) {
			ctx, err := b.transferContext(ctx, req.PolicyRevision)
			if err != nil {
				return library.TransferFingerprint{}, err
			}
			if !library.ValidName(req.Name) || !b.permits(req.Root, req.Directory) || !b.permits(req.Root, path.Join(req.Directory, req.Name)) {
				return library.TransferFingerprint{}, errors.New("permission_denied")
			}
			if req.KindOnly {
				return b.session.InspectTransferTargetKind(ctx, req.Root, req.Directory, req.Name)
			}
			if err := b.take(ctx); err != nil {
				return library.TransferFingerprint{}, err
			}
			defer func() { <-b.active }()
			return b.session.FingerprintTransferTarget(ctx, req.Root, req.Directory, req.Name, func(relative string) bool {
				return b.permits(req.Root, path.Join(req.Directory, req.Name, relative))
			})
		})
	if writes {
		transferTool(server, identity, "sftp_upload_confirm_prefix", "Persist an acknowledged upload range while its SSH session stays open.",
			func(ctx context.Context, req sftpConfirmRequest) (sftpCheckpoint, error) {
				l, err := b.get(req.ID)
				if err != nil {
					return sftpCheckpoint{}, err
				}
				defer l.mu.Unlock()
				return l.confirmSFTPPrefix(ctx, req)
			})
		transferTool(server, identity, "sftp_upload_begin", "Stage a new file for SFTP upload.",
			func(ctx context.Context, req sftpUploadRequest) (sftpTransferReply, error) {
				ctx, err := b.transferContext(ctx, req.PolicyRevision)
				if err != nil {
					return sftpTransferReply{}, err
				}
				policy, _ := library.ActiveTransferPolicy(ctx)
				if req.GzipBytes < 0 || req.GzipBytes != 0 && req.GzipBytes >= req.Bytes {
					return sftpTransferReply{}, errors.New("invalid compressed transfer size")
				}
				if req.Batch && (!req.Tree || req.KeepBoth || req.Bytes > policy.BatchArchiveLimit()) {
					return sftpTransferReply{}, errors.New("invalid small-file transfer batch")
				}
				if req.TargetSHA256 != "" {
					digest, err := hex.DecodeString(req.TargetSHA256)
					if err != nil || len(digest) != sha256.Size || req.DirectoryIdentity == "" || req.KeepBoth || req.Tree || req.Batch {
						return sftpTransferReply{}, errors.New("invalid replacement target digest or directory")
					}
				}
				var targets map[string]sftpBatchTarget
				if len(req.Members) != 0 {
					if !req.Batch {
						return sftpTransferReply{}, errors.New("members requires a small-file transfer batch")
					}
					var err error
					targets, err = b.prepareSFTPBatchTargets(ctx, req)
					if err != nil {
						return sftpTransferReply{}, err
					}
				}
				progress, err := b.beginUpload(ctx, req.beginUploadRequest, req.Tree, targets, req.TargetSHA256, req.Members)
				if err != nil {
					return sftpTransferReply{}, err
				}
				receipt := downloadReceipt{ID: progress.ID, Name: req.Name, Bytes: req.Bytes, SHA256: req.SHA256}
				return b.openSFTPSlot(ctx, host, identity, receipt, req.PublicKey, true, nil, "", req.GzipBytes, false, req.Batch)
			})
		transferTool(server, identity, "sftp_upload_commit", "Drain SSH sessions, verify the private stage, and publish the uploaded file.",
			func(ctx context.Context, req transferID) (uploadReceipt, error) {
				return b.commitSFTP(ctx, req.ID)
			})
		transferTool(server, identity, "sftp_upload_checkpoint", "Verify the received SFTP prefix and authorize continuation.",
			func(ctx context.Context, req transferID) (sftpCheckpoint, error) {
				l, err := b.get(req.ID)
				if err != nil {
					return sftpCheckpoint{}, err
				}
				defer l.mu.Unlock()
				return l.checkpointSFTPUpload(ctx)
			})
		transferTool(server, identity, "sftp_move_finalize", "Recoverably remove a file or folder if it still matches the SFTP move snapshot.",
			func(ctx context.Context, req transferID) (sftpMoveReceipt, error) {
				return b.finalizeSFTPMove(ctx, req.ID)
			})
	}
}

func (l *transferLease) renewSFTPAdmission(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.sftp.lease.Expires = time.Now().Add(transferLifetime)
	return writeSFTPAdmission(l.sftp.host.settings.AdmissionDir, l.sftp.lease)
}

func (l *transferLease) checkpointSFTPUpload(ctx context.Context) (sftpCheckpoint, error) {
	if l.sftp == nil || !l.sftp.lease.Upload || l.sealedSFTP {
		return sftpCheckpoint{}, errInvalidLease
	}
	slot, host := l.sftp.lease.Slot, l.sftp.host
	if err := host.retire(ctx, slot); err != nil {
		return sftpCheckpoint{}, err
	}
	payload, size, err := openSFTPPayload(host.payload(slot), l.sftpPayloadSize())
	if err != nil {
		return sftpCheckpoint{}, err
	}
	defer payload.Close()
	if err := payload.Sync(); err != nil {
		return sftpCheckpoint{}, err
	}
	digest, err := l.saveSFTPPrefix(ctx, payload, size)
	if err != nil {
		return sftpCheckpoint{}, err
	}
	return sftpCheckpoint{Next: size, SHA256: digest}, l.renewSFTPAdmission(ctx)
}

func (b *transferBroker) openSFTPSlot(ctx context.Context, host *SFTPHost, identity remoteIdentity,
	receipt downloadReceipt, publicKey string, upload bool, moveSource *library.Entry, moveProof string,
	gzipBytes int64, compress, batch bool) (reply sftpTransferReply, err error) {
	l, err := b.get(receipt.ID)
	if err != nil {
		return reply, err
	}
	defer func() {
		l.mu.Unlock()
		if err != nil {
			b.cancel(receipt.ID)
		}
	}()
	key, err := parseSFTPToolPublicKey(publicKey)
	if err != nil {
		return reply, err
	}
	if moveSource != nil {
		snapshotProof := receipt.SHA256
		if moveSource.Directory {
			archive, err := os.Open(l.stage)
			if err != nil {
				return reply, err
			}
			fingerprint, readErr := library.FingerprintTransferArchive(ctx, archive)
			if err := errors.Join(readErr, archive.Close()); err != nil {
				return reply, err
			}
			snapshotProof = fingerprint.SHA256
		}
		if snapshotProof != moveProof {
			return reply, library.ErrSourceRevision
		}
	}
	slot, err := host.reserve()
	if err != nil {
		return reply, err
	}
	l.sftp = &sftpTransfer{host: host, lease: sftpSlotLease{
		Slot: slot, TransferID: receipt.ID, Account: identity.account, Upload: upload,
		Authority: ssh.FingerprintSHA256(host.ca.PublicKey()), ToolKey: ssh.FingerprintSHA256(key),
	}, moveSource: moveSource, moveDigest: moveProof, wireSize: gzipBytes, batch: batch}
	if err := l.prepareSFTPPayload(ctx, upload, compress); err != nil {
		return reply, err
	}
	if err := b.prepareSFTPRecovery(ctx, l, identity, receipt, upload, batch); err != nil {
		return reply, err
	}
	l.touched = time.Now()
	l.sftp.lease.Expires = l.touched.Add(transferLifetime)
	if err := writeSFTPAdmission(host.settings.AdmissionDir, l.sftp.lease); err != nil {
		return reply, err
	}
	return sftpTransferReply{downloadReceipt: receipt, Address: host.settings.Address, HostKey: host.settings.HostKey, Slot: slot,
		GzipBytes: l.sftp.wireSize, Resumable: true}, nil
}

func (b *transferBroker) finalizeSFTPMove(ctx context.Context, id string) (sftpMoveReceipt, error) {
	requestID := "move-" + id
	prior, err := b.session.CommandReceipt(ctx, requestID)
	if err == nil {
		return sftpCommandReceipt[sftpMoveReceipt](prior, sftpMoveTool)
	}
	if !errors.Is(err, library.ErrCommandMissing) {
		return sftpMoveReceipt{}, err
	}
	l, err := b.get(id)
	if err != nil {
		return sftpMoveReceipt{}, err
	}
	defer l.mu.Unlock()
	if l.sftp == nil || l.sftp.moveSource == nil || b.files == nil {
		return sftpMoveReceipt{}, errInvalidLease
	}
	entry := *l.sftp.moveSource
	if !permitsRemoteMutation(b.session.Workspace, b.stateDirectory, entry) {
		return sftpMoveReceipt{}, errors.New("permission_denied")
	}
	source, err := b.session.CaptureIndexedImportSource(ctx, entry)
	if err != nil {
		return sftpMoveReceipt{}, library.ErrSourceRevision
	}
	record := library.CommandReceipt{RequestID: requestID, ToolID: sftpMoveTool, Target: id}
	prior, admitted, err := b.session.AdmitCommand(ctx, record, transferID{ID: id})
	if err != nil {
		return sftpMoveReceipt{}, err
	}
	if !admitted {
		return sftpCommandReceipt[sftpMoveReceipt](prior, sftpMoveTool)
	}
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	receipt, err := b.files.RetireVerified(run, source, l.sftp.moveDigest)
	if receipt.Path != "" || err == nil {
		b.session.Refresh()
	}
	result := sftpMoveReceipt{OperationID: receipt.OperationID, UndoToken: receipt.UndoToken}
	saveErr := b.recordSFTPCommand(ctx, requestID, result.OperationID != "" || result.UndoToken != "", result, err)
	return result, errors.Join(err, saveErr)
}

func (l *transferLease) prepareSFTPPayload(ctx context.Context, upload, compress bool) (err error) {
	name := l.sftp.host.payload(l.sftp.lease.Slot)
	payload, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, payload.Close()) }()
	if upload {
		return payload.Chmod(0o660)
	}
	buffer := make([]byte, transferChunk)
	for offset := int64(0); offset < l.size; {
		chunk := buffer[:min(int64(len(buffer)), l.size-offset)]
		if err := l.readRange(ctx, offset, chunk); err != nil {
			return err
		}
		written, err := payload.Write(chunk)
		if err != nil {
			return err
		}
		offset += int64(written)
	}
	if compress {
		packed, size, err := library.CompressTransfer(ctx, payload, l.size, l.downloadTree, filepath.Dir(name))
		if err != nil {
			return err
		}
		if packed != nil {
			defer os.Remove(packed.Name())
			if err := errors.Join(packed.Chmod(0o640), packed.Sync(), packed.Close()); err != nil {
				return err
			}
			// The temporary file inherits the provisioned slot's group.
			if err := os.Rename(packed.Name(), name); err != nil {
				return err
			}
			l.sftp.wireSize = size
			return nil
		}
	}
	return errors.Join(payload.Sync(), payload.Chmod(0o640))
}

func (b *transferBroker) commitSFTP(ctx context.Context, id string) (uploadReceipt, error) {
	prior, err := b.session.CommandReceipt(ctx, id)
	if err == nil {
		return sftpCommandReceipt[uploadReceipt](prior, sftpCommitTool)
	}
	if !errors.Is(err, library.ErrCommandMissing) {
		return uploadReceipt{}, err
	}
	l, err := b.get(id)
	if err != nil {
		return uploadReceipt{}, err
	}
	err = l.sealSFTPUpload(ctx)
	l.mu.Unlock()
	if err != nil {
		return uploadReceipt{}, err
	}
	record := library.CommandReceipt{RequestID: id, ToolID: sftpCommitTool, Target: id}
	prior, admitted, err := b.session.AdmitCommand(ctx, record, transferID{ID: id})
	if err != nil {
		return uploadReceipt{}, err
	}
	if !admitted {
		return sftpCommandReceipt[uploadReceipt](prior, sftpCommitTool)
	}
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	receipt, err := b.commit(run, id)
	saveErr := b.recordSFTPCommand(ctx, id, receipt.Path != "" || receipt.Batch != nil, receipt, err)
	if saveErr == nil && l.recoveryPath != "" {
		_ = os.RemoveAll(l.recoveryPath)
	}
	return receipt, errors.Join(err, saveErr)
}

func (b *transferBroker) recordSFTPCommand(ctx context.Context, id string, hasReceipt bool, receipt any, operationErr error) error {
	state, problem := "completed", ""
	if operationErr != nil {
		state, problem = "failed", "operation_failed"
		if hasReceipt {
			state, problem = "completed", "storage_error"
		}
	}
	save, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	return b.session.CompleteCommand(save, id, state, problem, receipt)
}

func sftpCommandReceipt[T any](record library.CommandReceipt, tool string) (T, error) {
	var receipt T
	if record.ToolID != tool {
		return receipt, library.ErrCommandConflict
	}
	if record.State != "completed" {
		return receipt, errors.New("invalid_state")
	}
	body, err := json.Marshal(record.Result)
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal(body, &receipt); err != nil {
		return receipt, err
	}
	if record.Problem != "" {
		return receipt, errors.New(record.Problem)
	}
	return receipt, nil
}

func (l *transferLease) sealSFTPUpload(ctx context.Context) (err error) {
	if l.receipt != nil || l.sealedSFTP {
		return nil
	}
	if l.sftp == nil || !l.sftp.lease.Upload {
		return errInvalidLease
	}
	slot, host := l.sftp.lease.Slot, l.sftp.host
	if err := host.retire(ctx, slot); err != nil {
		return err
	}
	received, size, err := openSFTPPayload(host.payload(slot), l.sftpPayloadSize())
	if err != nil {
		return err
	}
	defer received.Close()
	if size != l.sftpPayloadSize() {
		return errors.New("SFTP upload stage has an unexpected size or type")
	}
	private, err := os.OpenFile(l.stage, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	copyErr := library.CopyTransferPayload(ctx, private, received, l.size, l.sftp.wireSize > 0)
	if err := errors.Join(copyErr, private.Close()); err != nil {
		return err
	}
	l.offset = l.size
	l.sealedSFTP = true
	return nil
}

func (l *transferLease) sftpPayloadSize() int64 {
	if l.sftp.wireSize > 0 {
		return l.sftp.wireSize
	}
	return l.size
}

func openSFTPPayload(path string, limit int64) (*os.File, int64, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, 0, errors.New("invalid SFTP upload stage")
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, 0, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		_ = file.Close()
		return nil, 0, errors.New("SFTP upload stage changed")
	}
	return file, opened.Size(), nil
}

func (l *transferLease) releaseSFTP() error {
	if l.sftp == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := l.sftp.host.release(ctx, l.sftp.lease.Slot); err != nil {
		return err
	}
	l.sftp = nil
	return nil
}
