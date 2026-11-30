package library

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

func (record recoveryRecord) validRestore() bool {
	if record.RestoreID == "" {
		return record.RestoreProof == nil
	}
	if !validOperationToken(record.RestoreID) || record.RestoreID == record.OperationID || record.RestoreStarted == 0 {
		return false
	}
	if record.RestoreProof == nil {
		return record.RestoredAt == 0
	}
	expected := record.AssetIdentity
	if record.Cross != nil && record.Cross.RestoredIdentity != "" {
		expected = record.Cross.RestoredIdentity
	}
	return record.RestoreProof.valid() && record.RestoreProof.Identity == expected
}

func (record *recoveryRecord) prepareRestore(ctx context.Context, slot *os.Root, items []undoItem) error {
	started := record.RestoreStarted != 0
	if record.RestoreStarted == 0 {
		record.RestoreStarted = max(record.Created, record.RetainedAt, time.Now().UnixNano())
	}
	if record.RestoreID == "" && (record.Cross == nil || record.Cross.RestoredIdentity == "") {
		record.RestoreID = UndoToken(operationPrefix + rand.Text())
		started = false
	}
	if record.Cross == nil {
		newProof := record.RestoreProof == nil
		if err := record.setRestoreProof(slot, recoveryAsset, items); err != nil {
			return err
		}
		if newProof {
			started = false
		}
	}
	if started {
		return nil
	}
	return writeRecoveryRecord(ctx, slot, *record, true)
}

func (record *recoveryRecord) setRestoreProof(root *os.Root, name string, items []undoItem) error {
	proof, err := proofForOperation(root, name, items)
	if err != nil {
		return err
	}
	if record.RestoreProof != nil && *record.RestoreProof != proof {
		return ErrUndoChanged
	}
	record.RestoreProof = &proof
	return nil
}

func (record recoveryRecord) restoreLocation() operationLocation {
	return operationLocation{Root: record.Root, Relative: record.Relative, Mount: record.MountIdentity, Parent: record.ParentIdentity}
}

func (record recoveryRecord) restoreReceipt() Receipt {
	return Receipt{Action: Undo, Path: record.restoreLocation().absolutePath(),
		OperationID: record.RestoreID, UndoToken: record.RestoreID}
}

func (record recoveryRecord) readRestoreInverse(workspace *os.Root, session *Session) (int64, error) {
	if record.RestoreID == "" {
		return 0, nil
	}
	inverse, err := readOperationRecord(workspace, session, record.RestoreID)
	if errors.Is(err, ErrUndoUnavailable) {
		_, probe := workspace.Lstat(string(record.RestoreID) + ".json")
		if errors.Is(probe, fs.ErrNotExist) && record.RestoredAt == 0 {
			return 0, nil
		}
		return 0, errors.Join(ErrUndoChanged, probe)
	}
	if err != nil {
		return 0, err
	}
	if record.RestoreProof == nil || inverse.Action != Restore || !inverse.Published ||
		inverse.UndoOf != record.Token || inverse.Output != record.restoreLocation() ||
		inverse.Result != *record.RestoreProof || inverse.Created < record.RestoreStarted ||
		record.RestoredAt != 0 && inverse.Created != record.RestoredAt {
		return 0, ErrUndoChanged
	}
	return inverse.Created, nil
}

func (record recoveryRecord) commitRestore(ctx context.Context, workspace, slot *os.Root, finished int64) error {
	if record.RestoredAt == finished {
		return nil
	}
	// A prior receipt publish may have returned before its directory sync.
	if err := syncRecoveryDirectory(workspace); err != nil {
		return err
	}
	record.RestoredAt = finished
	return writeRecoveryRecord(context.WithoutCancel(ctx), slot, record, true)
}

func recordRestoreResult(ctx context.Context, workspace, slot, parent *os.Root, session *Session, token UndoToken,
	receipt Receipt, restoreErr error, sameVolumeOriginal []undoItem) error {
	if receipt.Path == "" {
		return restoreErr
	}
	if _, err := slot.Lstat(recoveryAsset); err == nil {
		if restoreErr != nil {
			return restoreErr
		}
		return ErrUndoChanged
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(restoreErr, err)
	}
	ctx = context.WithoutCancel(ctx)
	record, err := readRecovery(slot, operationOwner(session), token)
	if err != nil {
		return errors.Join(restoreErr, err)
	}
	name := filepath.Base(filepath.FromSlash(record.Relative))
	if !record.hasRestoredIdentity(parent, name) {
		return errors.Join(restoreErr, ErrUndoChanged)
	}
	if restoreErr != nil {
		// A cleanup warning is allowed after the replacement is durable.
		if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot)); err != nil {
			return errors.Join(restoreErr, err)
		}
	}
	finished := max(record.RestoreStarted, time.Now().UnixNano())
	if record.RestoreID == "" {
		record.RestoredAt = finished
		return errors.Join(restoreErr, writeRecoveryRecord(ctx, slot, record, true))
	}
	if record.RestoreProof == nil {
		return errors.Join(restoreErr, ErrUndoChanged)
	}
	// A fresh same-volume rename moves the original witness. Recovery retry
	// and cross-volume publication have already verified the restored proof.
	if sameVolumeOriginal != nil {
		if err := matchUndoItems(ctx, parent, name, sameVolumeOriginal); err != nil {
			return errors.Join(restoreErr, err)
		}
	}
	inverse := operationRecord{
		Version: 1, ID: record.RestoreID, Workspace: record.WorkspaceID, Action: Restore,
		Created: finished, Published: true, UndoOf: record.Token, Output: record.restoreLocation(), Result: *record.RestoreProof,
	}
	if !inverse.valid(inverse.ID) {
		return errors.Join(restoreErr, ErrUndoChanged)
	}
	if err := writeOperationRecord(ctx, workspace, inverse, false); err != nil {
		return errors.Join(restoreErr, err)
	}
	record.RestoredAt = finished
	return errors.Join(restoreErr, writeRecoveryRecord(ctx, slot, record, true))
}
