package library

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type crossVolumeMoveData struct {
	SourceProof   operationProof `json:"source_proof"`
	SourceStageID string         `json:"source_stage_identity"`
	TargetStageID string         `json:"target_stage_identity"`
	StageNonce    string         `json:"stage_nonce"`
	Cleaned       bool           `json:"cleaned,omitempty"`
}

func (cross crossVolumeMoveData) valid() bool {
	return cross.SourceProof.valid() && cross.SourceStageID != "" && cross.TargetStageID != "" &&
		validOperationToken(UndoToken(operationPrefix+cross.StageNonce))
}

func (record operationRecord) crossMoveStages() (string, string) {
	suffix := string(record.ID) + "-" + record.CrossMove.StageNonce
	return ".gasset-move-source-" + suffix, ".gasset-move-target-" + suffix
}

type crossMoveStageError struct {
	message string
	cause   error
}

func (err crossMoveStageError) Error() string { return err.message }
func (err crossMoveStageError) Unwrap() error { return err.cause }

func (record operationRecord) hideCrossMoveStages(err error) error {
	if err == nil {
		return nil
	}
	source, target := record.crossMoveStages()
	message := err.Error()
	if !strings.Contains(message, source) && !strings.Contains(message, target) {
		return err
	}
	message = strings.NewReplacer(source, "[move source stage]", target, "[move target stage]").Replace(message)
	return crossMoveStageError{message: message, cause: err}
}

// prepareCrossVolumeMove persists both witnesses before either live path changes.
// Before the prepare marker is attempted, only an empty stage or a fully proved
// copy can be removed. A write failure can follow placement of that marker, so
// both stages must survive it.
func (record *operationRecord) prepareCrossVolumeMove(ctx context.Context, workspace *os.Root, replace bool) (problem error) {
	if record.Action != Move || record.Source == nil || record.CrossMove != nil ||
		!validOperationToken(record.ID) || !record.Result.valid() {
		return ErrUndoUnavailable
	}
	source, from, err := record.Source.open()
	if err != nil {
		return err
	}
	defer source.Close()
	target, to, err := record.Output.open()
	if err != nil {
		return err
	}
	defer target.Close()
	if err := crossMoveAbsent(target, to); err != nil {
		return err
	}

	sourceItems, err := record.Result.verifiedItems(ctx, source, from)
	if err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	if err := checkCrossMoveVolumes(ctx, source, from, target, sourceItems); err != nil {
		return err
	}

	prepared := *record
	prepared.CrossMove = &crossVolumeMoveData{SourceProof: record.Result, StageNonce: rand.Text()}
	defer func() { problem = prepared.hideCrossMoveStages(problem) }()
	sourceName, targetName := prepared.crossMoveStages()
	sourceStage, sourceID, err := newRecoveryStage(source, sourceName)
	if err != nil {
		return err
	}
	defer sourceStage.Close()
	keepStages := false
	defer func() {
		if !keepStages {
			_ = removeEmptyRecoveryStage(source, sourceStage, sourceName, sourceID)
		}
	}()
	targetStage, targetID, err := newRecoveryStage(target, targetName)
	if err != nil {
		return err
	}
	defer targetStage.Close()
	var copied []undoItem
	defer func() {
		if !keepStages {
			if len(copied) > 0 {
				_ = removeOperationSnapshot(context.WithoutCancel(ctx), targetStage, recoveryAsset, copied)
			}
			_ = removeEmptyRecoveryStage(target, targetStage, targetName, targetID)
		}
	}()

	copied, err = copyRecoveryAsset(ctx, source, from, targetStage, recoveryAsset, sourceItems)
	if err != nil {
		return err
	}
	prepared.Result, err = proofForOperation(targetStage, recoveryAsset, copied)
	if err != nil {
		return err
	}
	prepared.CrossMove.SourceStageID = sourceID
	prepared.CrossMove.TargetStageID = targetID
	// copyRecoveryAsset already synced the target stage and its contents.
	if err := errors.Join(syncRecoveryDirectory(sourceStage), syncRecoveryDirectory(source),
		syncRecoveryDirectory(target)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	keepStages = true
	// A non-nil CrossMove on failure means the marker write was attempted.
	// The caller can confirm it by reopening and comparing the exact marker.
	*record = prepared
	return writeOperationRecord(ctx, workspace, prepared, replace)
}

func checkCrossMoveVolumes(ctx context.Context, source *os.Root, name string, target *os.Root, items []undoItem) error {
	sourceVolume, err := recoveryVolume(source, ".")
	if err != nil {
		return err
	}
	targetVolume, err := recoveryVolume(target, ".")
	if err != nil {
		return err
	}
	if sourceVolume == targetVolume {
		return ErrUndoUnavailable
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		volume, err := recoveryVolume(source, filepath.Join(name, filepath.FromSlash(item.relative)))
		if err != nil || volume != sourceVolume {
			return errors.Join(ErrUndoUnavailable, err)
		}
	}
	return nil
}

func crossMoveAbsent(parent *os.Root, name string) error {
	_, err := parent.Lstat(name)
	switch {
	case err == nil:
		return ErrConflict
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return err
	}
}

func checkCrossMoveStage(parent *os.Root, name, identity string) error {
	current, err := recoveryIdentity(parent, name, nil)
	if err != nil || current != identity {
		return errors.Join(ErrUndoChanged, err)
	}
	return nil
}

// resumeCrossVolumeMove executes the same state machine in either direction.
// Placement and source retirement are recognized by the exact persisted proofs.
func (record *operationRecord) resumeCrossVolumeMove(ctx context.Context, session *Session, workspace *os.Root,
	receipt Receipt) (_ Receipt, problem error) {
	cross := record.CrossMove
	if session == nil || session.Workspace.ID != record.Workspace || record.Source == nil ||
		cross == nil || !cross.valid() || !undoRootAllowed(session, record.Source.Root) ||
		!undoRootAllowed(session, record.Output.Root) {
		return Receipt{}, ErrUndoUnavailable
	}
	if record.Published && cross.Cleaned {
		return receipt, nil
	}
	defer func() { problem = record.hideCrossMoveStages(problem) }()
	source, from, err := record.Source.open()
	if err != nil {
		return Receipt{}, err
	}
	defer source.Close()
	target, to, err := record.Output.open()
	if err != nil {
		return Receipt{}, err
	}
	defer target.Close()
	if err := syncRecoveryDirectory(workspace); err != nil {
		return Receipt{}, err
	}

	if !record.Published {
		if err := record.placeCrossMoveTarget(ctx, session, source, from, target, to); err != nil {
			return Receipt{}, err
		}
		verified, err := record.retireCrossMoveSource(context.WithoutCancel(ctx), session, workspace, source, from, target, to)
		if err != nil {
			// Report the known output if it passed proof before a later failure.
			if verified {
				return receipt, err
			}
			return Receipt{}, err
		}
	}
	return receipt, record.cleanCrossMove(context.WithoutCancel(ctx), workspace, source, target, to)
}

func (record operationRecord) placeCrossMoveTarget(ctx context.Context, session *Session,
	source *os.Root, from string, target *os.Root, to string) error {
	if record.Result.matchesIdentity(target, to) {
		return nil
	}
	if err := crossMoveAbsent(target, to); err != nil {
		return err
	}
	if err := record.CrossMove.SourceProof.verify(ctx, source, from); err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	_, targetStageName := record.crossMoveStages()
	stage, err := openRecoveryStage(target, targetStageName, record.CrossMove.TargetStageID)
	if err != nil {
		return err
	}
	defer stage.Close()
	if err := record.Result.verify(ctx, stage, recoveryAsset); err != nil {
		return err
	}
	if err := errors.Join(ctx.Err(), session.Context.Err(), record.checkUndoLocations(target, source)); err != nil {
		return err
	}
	if err := checkCrossMoveStage(target, targetStageName, record.CrossMove.TargetStageID); err != nil {
		return err
	}
	if err := checkPublicationGuard(ctx); err != nil {
		return err
	}
	return moveUnoccupied(stage, recoveryAsset, target, to)
}

func (record *operationRecord) retireCrossMoveSource(ctx context.Context, session *Session,
	workspace, source *os.Root, from string, target *os.Root, to string) (bool, error) {
	sourceStageName, targetStageName := record.crossMoveStages()
	cross := record.CrossMove
	stagedTarget, err := openRecoveryStage(target, targetStageName, cross.TargetStageID)
	if err != nil {
		return false, err
	}
	defer stagedTarget.Close()
	// Placements change directories on both sides of the rename. The copied
	// output must be durable before the source name can be retired.
	if err := errors.Join(syncRecoveryDirectory(target), syncRecoveryDirectory(stagedTarget)); err != nil {
		return false, err
	}
	stage, err := openRecoveryStage(source, sourceStageName, cross.SourceStageID)
	if err != nil {
		return false, err
	}
	defer stage.Close()
	verified := false
	if !cross.SourceProof.matchesIdentity(stage, recoveryAsset) {
		if err := crossMoveAbsent(stage, recoveryAsset); err != nil {
			return false, errors.Join(ErrUndoChanged, err)
		}
		sourceErr := cross.SourceProof.verify(ctx, source, from)
		// Verify the live output once after placement and just before source
		// retirement. The same check applies when a retry finds it in place.
		if err := record.Result.verify(ctx, target, to); err != nil {
			return false, err
		}
		verified = true
		if sourceErr != nil {
			return verified, errors.Join(ErrSourceRevision, sourceErr)
		}
		if err := errors.Join(session.Context.Err(), record.checkUndoLocations(target, source),
			checkCrossMoveStage(source, sourceStageName, cross.SourceStageID)); err != nil {
			return verified, err
		}
		if err := moveUnoccupied(source, from, stage, recoveryAsset); err != nil {
			return verified, err
		}
		if err := cross.SourceProof.verify(ctx, stage, recoveryAsset); err != nil {
			// Restore a changed source exclusively; if its live name became
			// occupied, both versions remain available for explicit recovery.
			back := errors.Join(record.checkUndoLocations(target, source),
				checkCrossMoveStage(source, sourceStageName, cross.SourceStageID))
			if back == nil {
				back = moveUnoccupied(stage, recoveryAsset, source, from)
			}
			return verified, errors.Join(ErrSourceRevision, err, back, syncRecoveryDirectory(source), syncRecoveryDirectory(stage))
		}
	} else if err := cross.SourceProof.verify(ctx, stage, recoveryAsset); err != nil {
		return false, err
	}
	if err := record.Result.verify(ctx, target, to); err != nil {
		return verified, err
	}
	if err := errors.Join(syncRecoveryDirectory(source), syncRecoveryDirectory(stage)); err != nil {
		return true, err
	}
	published := *record
	published.Published = true
	if err := writeOperationRecord(ctx, workspace, published, true); err != nil {
		return true, err
	}
	*record = published
	return true, nil
}

func (record *operationRecord) cleanCrossMove(ctx context.Context, workspace, source, target *os.Root, to string) error {
	sourceName, targetName := record.crossMoveStages()
	cross := record.CrossMove
	if err := record.checkUndoLocations(target, source); err != nil {
		return err
	}
	if err := record.removeCrossMoveRetired(ctx, source, sourceName, target, to); err != nil {
		return err
	}
	targetStage, err := openRecoveryStage(target, targetName, cross.TargetStageID)
	if err == nil {
		defer targetStage.Close()
		err = removeEmptyRecoveryStage(target, targetStage, targetName, cross.TargetStageID)
	}
	if errors.Is(err, fs.ErrNotExist) {
		// A prior attempt may have removed the stage before syncing its parent.
		err = syncRecoveryDirectory(target)
	}
	if err != nil {
		return err
	}
	cleaned := *record
	completion := *cross
	completion.Cleaned = true
	cleaned.CrossMove = &completion
	if err := writeOperationRecord(ctx, workspace, cleaned, true); err != nil {
		return err
	}
	*record = cleaned
	return nil
}

func (record operationRecord) removeCrossMoveRetired(ctx context.Context, source *os.Root, stageName string,
	target *os.Root, to string) error {
	cross := record.CrossMove
	stage, err := openRecoveryStage(source, stageName, cross.SourceStageID)
	if errors.Is(err, fs.ErrNotExist) {
		// The durable publication preceded cleanup. No source object remains
		// here, so finishing the marker must not depend on later live edits.
		return syncRecoveryDirectory(source)
	}
	if err != nil {
		return err
	}
	defer stage.Close()
	if _, err := stage.Lstat(recoveryAsset); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		items, err := cross.SourceProof.verifiedItems(ctx, stage, recoveryAsset)
		if err != nil {
			return err
		}
		if err := record.Result.verify(ctx, target, to); err != nil {
			return err
		}
		if err := errors.Join(record.checkUndoLocations(target, source),
			checkCrossMoveStage(source, stageName, cross.SourceStageID)); err != nil {
			return err
		}
		if err := removeOperationSnapshot(ctx, stage, recoveryAsset, items); err != nil {
			return err
		}
	}
	return removeEmptyRecoveryStage(source, stage, stageName, cross.SourceStageID)
}
