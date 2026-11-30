package library

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type recoveryCrossVolume struct {
	OriginalIdentity     string `json:"original_identity,omitempty"`
	SourceStageIdentity  string `json:"source_stage_identity,omitempty"`
	SourceStageNonce     string `json:"source_stage_nonce,omitempty"`
	SourceRetired        bool   `json:"source_retired,omitempty"`
	RestoreStageIdentity string `json:"restore_stage_identity,omitempty"`
	RestoreStageNonce    string `json:"restore_stage_nonce,omitempty"`
	RestoredIdentity     string `json:"restored_identity,omitempty"`
}

func (cross recoveryCrossVolume) valid() bool {
	hasSourceStage := cross.SourceStageIdentity != ""
	return hasSourceStage == (cross.OriginalIdentity != "") &&
		(!cross.SourceRetired || hasSourceStage) &&
		(cross.SourceStageNonce == "" || hasSourceStage && validRecoveryToken(UndoToken(recoveryPrefix+cross.SourceStageNonce))) &&
		(cross.RestoredIdentity == "" || cross.RestoreStageIdentity != "") &&
		(cross.RestoreStageNonce == "" || cross.RestoreStageIdentity != "" &&
			validRecoveryToken(UndoToken(recoveryPrefix+cross.RestoreStageNonce)))
}

func (record recoveryRecord) sourceStage() string {
	name := ".gasset-recovery-source-" + string(record.Token)
	if record.Cross != nil && record.Cross.SourceStageNonce != "" {
		return name + "-" + record.Cross.SourceStageNonce
	}
	return name
}

func (record recoveryRecord) restoreStage() string {
	name := ".gasset-recovery-restore-" + string(record.Token)
	if record.Cross != nil && record.Cross.RestoreStageNonce != "" {
		name += "-" + record.Cross.RestoreStageNonce
	}
	return name
}

func newRecoveryStage(parent *os.Root, name string) (*os.Root, string, error) {
	if err := parent.Mkdir(name, 0o700); err != nil {
		return nil, "", err
	}
	stage, _, err := openRecoveryDirectory(parent, name)
	if err != nil {
		return nil, "", err
	}
	identity, err := recoveryIdentity(stage, ".", nil)
	if err != nil {
		_ = stage.Close()
		return nil, "", err
	}
	return stage, identity, nil
}

func openRecoveryStage(parent *os.Root, name, identity string) (*os.Root, error) {
	stage, _, err := openRecoveryDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	current, err := recoveryIdentity(stage, ".", nil)
	if err != nil || current != identity {
		_ = stage.Close()
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return stage, nil
}

func removeEmptyRecoveryStage(parent *os.Root, stage *os.Root, name, identity string) error {
	current, err := recoveryIdentity(parent, name, nil)
	if err != nil || current != identity {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := stage.Close(); err != nil {
		return err
	}
	if err := parent.Remove(name); err != nil {
		return err
	}
	return syncRecoveryDirectory(parent)
}

func (record recoveryRecord) checkCrossVolumeRetirement(parent *os.Root) error {
	cross := record.Cross
	if cross.SourceStageIdentity == "" || cross.SourceRetired {
		return nil
	}
	stage, err := openRecoveryStage(parent, record.sourceStage(), cross.SourceStageIdentity)
	if err != nil {
		return errors.Join(ErrUndoUnavailable, err)
	}
	defer stage.Close()
	current, err := recoveryIdentity(stage, recoveryAsset, nil)
	if err != nil || current != cross.OriginalIdentity {
		return errors.Join(ErrUndoUnavailable, err)
	}
	return nil
}

func (record recoveryRecord) deleteAcrossVolumes(ctx context.Context, session *Session,
	parent, slot *os.Root, name string, items []undoItem, receipt Receipt) (Receipt, error) {
	const incoming = "incoming"
	copyIdentity, err := stageRecoveryCopy(ctx, parent, name, slot, incoming, items)
	if err != nil {
		return Receipt{}, err
	}
	defer slot.RemoveAll(incoming)
	stageName := record.sourceStage()
	stage, stageIdentity, err := newRecoveryStage(parent, stageName)
	if err != nil {
		return Receipt{}, err
	}
	defer stage.Close()
	keepStage := false
	defer func() {
		if !keepStage {
			_ = removeEmptyRecoveryStage(parent, stage, stageName, stageIdentity)
		}
	}()

	record.Cross = &recoveryCrossVolume{OriginalIdentity: record.AssetIdentity, SourceStageIdentity: stageIdentity}
	record.AssetIdentity = copyIdentity
	if err := errors.Join(syncRecoveryDirectory(parent), writeRecoveryRecord(ctx, slot, record, true)); err != nil {
		return Receipt{}, err
	}
	if err := moveUnoccupied(slot, incoming, slot, recoveryAsset); err != nil {
		return Receipt{}, err
	}
	retired := false
	defer func() {
		if !retired && record.verifyAsset(context.Background(), slot, recoveryAsset) == nil {
			_ = slot.RemoveAll(recoveryAsset)
			_ = syncRecoveryDirectory(slot)
		}
	}()
	if err := syncRecoveryDirectory(slot); err != nil {
		return Receipt{}, err
	}
	if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
		return Receipt{}, err
	}
	if err := record.verifyParent(filepath.FromSlash(record.Relative), parent); err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	if err := matchUndoItems(ctx, parent, name, items); err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	if err := moveUnoccupied(parent, name, stage, recoveryAsset); err != nil {
		return Receipt{}, err
	}
	keepStage, retired = true, true
	if err := matchUndoItems(context.WithoutCancel(ctx), stage, recoveryAsset, items); err != nil {
		backErr := moveUnoccupied(stage, recoveryAsset, parent, name)
		if backErr == nil {
			keepStage, retired = false, false
			return Receipt{}, errors.Join(ErrSourceRevision, err, syncRecoveryDirectory(parent))
		}
		return receipt, errors.Join(ErrSourceRevision, err, backErr)
	}
	if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(stage)); err != nil {
		return receipt, err
	}
	record.Cross.SourceRetired = true
	if err := writeRecoveryRecord(context.WithoutCancel(ctx), slot, record, true); err != nil {
		return receipt, err
	}
	return receipt, record.cleanRecoverySource(context.WithoutCancel(ctx), parent)
}

func (record recoveryRecord) cleanRecoverySource(ctx context.Context, parent *os.Root) error {
	cross := record.Cross
	if cross.SourceStageIdentity == "" {
		return nil
	}
	name := record.sourceStage()
	stage, err := openRecoveryStage(parent, name, cross.SourceStageIdentity)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer stage.Close()
	if _, err := stage.Lstat(recoveryAsset); errors.Is(err, fs.ErrNotExist) {
		return removeEmptyRecoveryStage(parent, stage, name, cross.SourceStageIdentity)
	} else if err != nil {
		return err
	}
	var items []undoItem
	if record.OperationID != "" {
		items, err = record.retainedOutputProof().verifiedItems(ctx, stage, recoveryAsset)
	} else {
		original := record
		original.AssetIdentity = cross.OriginalIdentity
		items, err = original.verifiedAssetItems(ctx, stage, recoveryAsset)
	}
	if err != nil {
		return err
	}
	if err := removeOperationSnapshot(ctx, stage, recoveryAsset, items); err != nil {
		return err
	}
	return removeEmptyRecoveryStage(parent, stage, name, cross.SourceStageIdentity)
}

func (record recoveryRecord) restoreAcrossVolumes(ctx context.Context, session *Session,
	parent, slot *os.Root, name string, receipt Receipt) (Receipt, error) {
	if record.Cross == nil {
		record.Cross = &recoveryCrossVolume{}
	}
	cross := record.Cross
	if _, err := parent.Lstat(name); err == nil {
		identity, identifyErr := recoveryIdentity(parent, name, nil)
		if cross.RestoredIdentity == "" || identifyErr != nil || identity != cross.RestoredIdentity {
			return Receipt{}, ErrConflict
		}
		return receipt, record.finishCrossVolumeRestore(context.WithoutCancel(ctx), parent, slot)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Receipt{}, err
	}

	stageName := record.restoreStage()
	var stage *os.Root
	var err error
	if cross.RestoreStageIdentity != "" {
		stage, err = openRecoveryStage(parent, stageName, cross.RestoreStageIdentity)
	}
	if stage == nil && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		// An interruption before the stage identity is recorded can leave
		// an unknown directory. A new name preserves it and permits retry.
		cross.RestoreStageNonce = rand.Text()
		stageName = record.restoreStage()
		stage, cross.RestoreStageIdentity, err = newRecoveryStage(parent, stageName)
		if err == nil {
			cross.RestoredIdentity = ""
			record.RestoreProof = nil
			err = errors.Join(syncRecoveryDirectory(parent), writeRecoveryRecord(ctx, slot, record, true))
		}
	}
	if stage != nil {
		defer stage.Close()
	}
	if err != nil {
		return Receipt{}, err
	}
	newCandidate := cross.RestoredIdentity == ""
	if newCandidate {
		// This slot was durably registered before a copy began. A stopped
		// copy may leave an incomplete private candidate to replace.
		if err := discardVerifiedRecoveryTree(ctx, stage, recoveryAsset); err != nil {
			return Receipt{}, err
		}
		items, err := captureUndoItems(ctx, slot, recoveryAsset)
		if err != nil {
			return Receipt{}, err
		}
		if recoveryDigest(items) != record.Digest {
			return Receipt{}, ErrUndoChanged
		}
		cross.RestoredIdentity, err = stageRecoveryCopy(ctx, slot, recoveryAsset, stage, recoveryAsset, items)
		if err != nil {
			return Receipt{}, err
		}
	}
	restored := record
	restored.AssetIdentity = cross.RestoredIdentity
	staged, err := restored.verifiedAssetItems(ctx, stage, recoveryAsset)
	if err != nil {
		return Receipt{}, err
	}
	newProof := record.RestoreID != "" && record.RestoreProof == nil
	if record.RestoreID != "" {
		if err := record.setRestoreProof(stage, recoveryAsset, staged); err != nil {
			return Receipt{}, err
		}
	}
	if newCandidate || newProof {
		if err := writeRecoveryRecord(ctx, slot, record, true); err != nil {
			return Receipt{}, err
		}
	}
	if err := record.verifyParent(filepath.FromSlash(record.Relative), parent); err != nil {
		return Receipt{}, err
	}
	if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
		return Receipt{}, err
	}
	if err := moveUnoccupied(stage, recoveryAsset, parent, name); err != nil {
		return Receipt{}, err
	}
	if err := syncRecoveryDirectory(stage); err != nil {
		return receipt, err
	}
	return receipt, record.finishCrossVolumeRestore(context.WithoutCancel(ctx), parent, slot)
}

func (record recoveryRecord) finishCrossVolumeRestore(ctx context.Context, parent, slot *os.Root) error {
	name := filepath.Base(filepath.FromSlash(record.Relative))
	restored := record
	restored.AssetIdentity = record.Cross.RestoredIdentity
	published, err := restored.verifiedAssetItems(ctx, parent, name)
	if err != nil {
		return err
	}
	if record.RestoreID != "" {
		if record.RestoreProof == nil {
			return ErrUndoChanged
		}
		if err := record.setRestoreProof(parent, name, published); err != nil {
			return err
		}
	}
	if err := syncRecoveryDirectory(parent); err != nil {
		return err
	}
	cleanupErr := record.cleanRecoverySource(ctx, parent)
	stageName := record.restoreStage()
	stage, err := openRecoveryStage(parent, stageName, record.Cross.RestoreStageIdentity)
	if err == nil {
		defer stage.Close()
		cleanupErr = errors.Join(cleanupErr, removeEmptyRecoveryStage(parent, stage, stageName, record.Cross.RestoreStageIdentity))
	} else if !errors.Is(err, fs.ErrNotExist) {
		cleanupErr = errors.Join(cleanupErr, err)
	}
	items, err := record.verifiedAssetItems(ctx, slot, recoveryAsset)
	if err != nil {
		return errors.Join(cleanupErr, err)
	}
	const retired = "restored-backup"
	// The target is durable. Retire the backup's name atomically before
	// cleanup, so an interrupted cleanup cannot reopen this undo.
	if err := moveUnoccupied(slot, recoveryAsset, slot, retired); err != nil {
		return errors.Join(cleanupErr, err)
	}
	if err := syncRecoveryDirectory(slot); err != nil {
		return errors.Join(cleanupErr, err)
	}
	identity, err := recoveryIdentity(slot, retired, nil)
	if err != nil || identity != record.AssetIdentity {
		return errors.Join(cleanupErr, ErrUndoChanged, err)
	}
	if err := removeOperationSnapshot(ctx, slot, retired, items); err != nil {
		return errors.Join(cleanupErr, err)
	}
	return errors.Join(cleanupErr, syncRecoveryDirectory(slot))
}
