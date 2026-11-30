package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

func (record recoveryRecord) validRetention() bool {
	if record.OperationID == "" {
		return record.OperationDigest == "" && record.RetainedAt == 0 &&
			(record.Cross == nil || record.Cross.SourceStageNonce == "")
	}
	crossSourceValid := record.Cross == nil || record.Cross.SourceStageIdentity == "" && record.Cross.SourceStageNonce == "" ||
		record.Cross.SourceStageNonce != "" && record.Cross.SourceRetired == (record.RetainedAt != 0)
	return validOperationToken(record.OperationID) && len(record.OperationDigest) == sha256.Size*2 &&
		!record.Trashed &&
		(record.RetainedAt == 0 || record.RetainedAt >= record.Created) &&
		(record.RestoreStarted == 0 || record.RetainedAt != 0 && record.RestoreStarted >= record.RetainedAt) &&
		crossSourceValid
}

func (record recoveryRecord) retentionPending() bool {
	return record.OperationID != "" && record.RetainedAt == 0
}

func (record recoveryRecord) matchesRetention(operationID UndoToken, location operationLocation) bool {
	return record.OperationID == operationID && record.Root.ID == location.Root.ID &&
		record.Root.Path == location.Root.Path && record.Relative == location.Relative &&
		record.MountIdentity == location.Mount && record.ParentIdentity == location.Parent
}

func (record recoveryRecord) retainedOutputProof() operationProof {
	identity := record.AssetIdentity
	if record.Cross != nil && record.Cross.OriginalIdentity != "" {
		identity = record.Cross.OriginalIdentity
	}
	return operationProof{Identity: identity, Digest: record.OperationDigest}
}

// readRetainedOperation loads the linked receipt, including after restoration.
// The caller holds the Files write lock.
func (f *Files) readRetainedOperation(session *Session, operationID, token UndoToken,
	location operationLocation) (recoveryRecord, error) {
	if !validOperationToken(operationID) || !validRecoveryToken(token) || !undoRootAllowed(session, location.Root) {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return recoveryRecord{}, err
	}
	defer workspace.Close()
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if errors.Is(err, fs.ErrNotExist) {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	if err != nil {
		return recoveryRecord{}, err
	}
	defer slot.Close()
	record, err := readRecovery(slot, session, token)
	if err != nil {
		return recoveryRecord{}, err
	}
	if !record.matchesRetention(operationID, location) || record.RetainedAt == 0 {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	return record, nil
}

// retainOperationOutput publishes the fixed recovery token reserved in the
// forward operation journal. The caller holds the Files write lock.
func (f *Files) retainOperationOutput(ctx context.Context, session *Session, operationID, token UndoToken,
	location operationLocation, proof operationProof) (Receipt, error) {
	if session == nil || !validOperationToken(operationID) || !validRecoveryToken(token) ||
		!location.valid() || !proof.valid() || !undoRootAllowed(session, location.Root) {
		return Receipt{}, ErrUndoUnavailable
	}
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	if err := workspace.Mkdir(string(token), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Receipt{}, err
	}
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if err != nil {
		return Receipt{}, err
	}
	defer slot.Close()

	record, err := readRecovery(slot, session, token)
	receipt := Receipt{Action: Delete, Path: location.absolutePath(), UndoToken: token}
	if err == nil {
		if !record.matchesRetention(operationID, location) || record.retainedOutputProof() != proof {
			return Receipt{}, ErrUndoUnavailable
		}
		if record.RetainedAt != 0 {
			return receipt, nil
		}
		if err := syncRecoveryDirectory(workspace); err != nil {
			return Receipt{}, err
		}
	} else {
		if !errors.Is(err, ErrUndoUnavailable) {
			return Receipt{}, err
		}
		// Only an absent manifest permits first publication. A manifest
		// hidden by a different scope must never be overwritten.
		if _, err := slot.Lstat(recoveryManifest); !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, ErrUndoUnavailable
		}
		if _, err := slot.Lstat(recoveryAsset); !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, ErrUndoChanged
		}
	}

	parent, name, err := location.open()
	if err != nil {
		return Receipt{}, err
	}
	defer parent.Close()
	if record.OperationID == "" {
		record, err = f.prepareRetainedOutput(ctx, session, workspace, slot, parent, name, operationID, token, location, proof)
		if err != nil {
			return Receipt{}, err
		}
	}
	if record.Cross != nil {
		return record.resumeCrossVolumeRetention(ctx, session, parent, slot, name, receipt)
	}
	if _, err := slot.Lstat(recoveryAsset); err == nil {
		if err := proof.verify(ctx, slot, recoveryAsset); err != nil {
			return receipt, err
		}
		return receipt, record.commitRetention(ctx, parent, slot)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Receipt{}, err
	}

	items, err := record.verifyRetentionSource(ctx, session, parent, name)
	if err != nil {
		return Receipt{}, err
	}
	if err := moveUnoccupied(parent, name, slot, recoveryAsset); err != nil {
		if errors.Is(err, errCrossVolume) {
			return record.prepareCrossVolumeRetention(ctx, session, parent, slot, name, items, receipt)
		}
		return Receipt{}, err
	}
	if err := proof.verify(context.WithoutCancel(ctx), slot, recoveryAsset); err != nil {
		// The staged entry remains intact. If the original location is
		// occupied, retry never overwrites it or discards the staged data.
		return receipt, err
	}
	return receipt, record.commitRetention(ctx, parent, slot)
}

func (f *Files) prepareRetainedOutput(ctx context.Context, session *Session, workspace, slot, parent *os.Root,
	name string, operationID, token UndoToken, location operationLocation, proof operationProof) (recoveryRecord, error) {
	items, err := proof.verifiedItems(ctx, parent, name)
	if err != nil {
		return recoveryRecord{}, err
	}
	if err := f.checkRecoveryStorage(location.absolutePath(), items[0].info.IsDir()); err != nil {
		return recoveryRecord{}, err
	}
	record := recoveryRecord{
		Version: recoveryVersion, Token: token, WorkspaceID: session.Workspace.ID, Created: time.Now().UnixNano(),
		OperationID: operationID, OperationDigest: proof.Digest,
		Root: Root{ID: location.Root.ID, Path: location.Root.Path}, Relative: location.Relative,
		MountIdentity: location.Mount, ParentIdentity: location.Parent,
		AssetIdentity: proof.Identity, Digest: recoveryDigest(items),
	}
	if err := writeRecoveryRecord(ctx, slot, record, false); err != nil {
		return recoveryRecord{}, err
	}
	return record, syncRecoveryDirectory(workspace)
}

func (record recoveryRecord) verifyRetentionSource(ctx context.Context, session *Session,
	parent *os.Root, name string) ([]undoItem, error) {
	items, err := record.retainedOutputProof().verifiedItems(ctx, parent, name)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(ctx.Err(), session.Context.Err(),
		record.verifyParent(filepath.FromSlash(record.Relative), parent)); err != nil {
		return nil, err
	}
	if err := checkedIdentity(parent, name, items[0].info, true); err != nil {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return items, nil
}

func (record recoveryRecord) commitRetention(ctx context.Context, parent, slot *os.Root) error {
	if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot)); err != nil {
		return err
	}
	record.RetainedAt = max(record.Created, time.Now().UnixNano())
	if record.Cross != nil {
		record.Cross.SourceRetired = true
	}
	return writeRecoveryRecord(context.WithoutCancel(ctx), slot, record, true)
}

func (record recoveryRecord) retentionCandidate() string {
	return "incoming-" + record.Cross.SourceStageNonce
}

func (record recoveryRecord) prepareCrossVolumeRetention(ctx context.Context, session *Session,
	parent, slot *os.Root, name string, items []undoItem, receipt Receipt) (Receipt, error) {
	record.Cross = &recoveryCrossVolume{OriginalIdentity: record.AssetIdentity, SourceStageNonce: rand.Text()}
	candidateID, err := stageRecoveryCopy(ctx, parent, name, slot, record.retentionCandidate(), items)
	if err != nil {
		return Receipt{}, err
	}
	stage, identity, err := newRecoveryStage(parent, record.sourceStage())
	if err != nil {
		return Receipt{}, err
	}
	_ = stage.Close()
	record.Cross.SourceStageIdentity = identity
	record.AssetIdentity = candidateID
	if err := syncRecoveryDirectory(parent); err != nil {
		return Receipt{}, err
	}
	if err := writeRecoveryRecord(ctx, slot, record, true); err != nil {
		return Receipt{}, err
	}
	return record.resumeCrossVolumeRetention(ctx, session, parent, slot, name, receipt)
}

func (record recoveryRecord) resumeCrossVolumeRetention(ctx context.Context, session *Session,
	parent, slot *os.Root, name string, receipt Receipt) (Receipt, error) {
	stage, err := openRecoveryStage(parent, record.sourceStage(), record.Cross.SourceStageIdentity)
	if err != nil {
		return Receipt{}, err
	}
	defer stage.Close()
	if err := record.publishRetentionCandidate(ctx, slot); err != nil {
		return Receipt{}, err
	}

	if _, err := stage.Lstat(recoveryAsset); errors.Is(err, fs.ErrNotExist) {
		if _, err := record.verifyRetentionSource(ctx, session, parent, name); err != nil {
			return Receipt{}, err
		}
		if err := moveUnoccupied(parent, name, stage, recoveryAsset); err != nil {
			return Receipt{}, err
		}
	} else if err != nil {
		return Receipt{}, err
	}
	return record.finishCrossVolumeRetention(context.WithoutCancel(ctx), parent, slot, stage, receipt)
}

func (record recoveryRecord) finishCrossVolumeRetention(ctx context.Context, parent, slot, stage *os.Root,
	receipt Receipt) (Receipt, error) {
	if err := record.retainedOutputProof().verify(ctx, stage, recoveryAsset); err != nil {
		return receipt, err
	}
	if err := syncRecoveryDirectory(stage); err != nil {
		return receipt, err
	}
	// Recheck the copy after retiring the source. Its earlier proof cannot
	// authorize cleaning the original if the copy changed in the meantime.
	if err := record.verifyAsset(ctx, slot, recoveryAsset); err != nil {
		return receipt, err
	}
	if err := record.commitRetention(ctx, parent, slot); err != nil {
		return receipt, err
	}
	return receipt, record.cleanRecoverySource(ctx, parent)
}

func (record recoveryRecord) publishRetentionCandidate(ctx context.Context, slot *os.Root) error {
	candidate := record.retentionCandidate()
	if _, err := slot.Lstat(recoveryAsset); errors.Is(err, fs.ErrNotExist) {
		if err := record.verifyAsset(ctx, slot, candidate); err != nil {
			return err
		}
		if err := moveUnoccupied(slot, candidate, slot, recoveryAsset); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err := record.verifyAsset(ctx, slot, recoveryAsset); err != nil {
		return err
	}
	return syncRecoveryDirectory(slot)
}
