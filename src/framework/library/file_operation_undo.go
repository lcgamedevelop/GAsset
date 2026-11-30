package library

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

func (f *Files) undoOperation(ctx context.Context, session *Session, token UndoToken) (Receipt, error) {
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, session, token)
	if err != nil {
		return Receipt{}, err
	}
	if record.awaitingPublication() && record.Edit != nil && record.Edit.Transfer {
		output, name, err := record.Output.open()
		if err != nil {
			return Receipt{}, err
		}
		alreadyPlaced := record.Result.matchesIdentity(output, name)
		_ = output.Close()
		if !alreadyPlaced {
			return Receipt{}, ErrUndoUnavailable
		}
		if _, err := record.completeTransferReplacement(ctx, session, workspace); err != nil {
			return Receipt{}, err
		}
		record, err = readOperationRecord(workspace, session, token)
		if err != nil {
			return Receipt{}, err
		}
	}
	if record.awaitingPublication() || record.CrossMove != nil && !record.Published {
		return Receipt{}, ErrUndoUnavailable
	}
	if record.Action == Replace && record.Replace != nil {
		return record.reverseReplace(ctx, session, workspace)
	}
	if record.CrossMove != nil {
		if record.UndoOf != "" {
			parent, err := record.readCrossMoveParent(workspace, session)
			if err != nil {
				return Receipt{}, err
			}
			if parent.Undone == 0 {
				if err := parent.commitUndoAt(ctx, workspace, record.Created); err != nil {
					return Receipt{}, err
				}
			}
		}
		return f.reverseCrossVolumeMove(ctx, session, workspace, record)
	}
	if record.Undone != 0 {
		if record.InverseID != "" {
			return record.undoReceipt(), nil
		}
		return Receipt{}, ErrUndoUnavailable
	}
	if record.reversesByMove() {
		finished, err := record.readMoveInverse(workspace, session)
		if err != nil {
			return Receipt{}, err
		}
		if finished != 0 {
			return record.undoReceipt(), record.commitUndoAt(ctx, workspace, finished)
		}
	}
	if !record.reversesByMove() && record.Stage == "" {
		return f.retainCreatedEntry(ctx, session, workspace, record)
	}
	output, name, err := record.Output.open()
	if err != nil {
		return Receipt{}, err
	}
	defer output.Close()
	if record.reversesByMove() {
		return record.reverseMove(ctx, workspace, output, name)
	}
	return f.resumeStagedCreatedEntry(ctx, session, record, workspace, output, name)
}

func (record operationRecord) reversesByMove() bool {
	return record.Action == Move || record.Action == Rename
}

func (record operationRecord) undoReceipt() Receipt {
	location := record.Output
	if record.reversesByMove() && record.Source != nil {
		location = *record.Source
	}
	return Receipt{Action: Undo, Path: location.absolutePath(), OperationID: record.InverseID, UndoToken: record.InverseID}
}

func (f *Files) retainCreatedEntry(ctx context.Context, session *Session, workspace *os.Root,
	record operationRecord) (Receipt, error) {
	if record.InverseID == "" {
		record.InverseID = UndoToken(recoveryPrefix + rand.Text())
		if err := record.beginUndo(ctx, workspace); err != nil {
			return Receipt{}, err
		}
	}
	retained, err := f.retainOperationOutput(ctx, session, record.ID, record.InverseID, record.Output, record.Result)
	if err != nil {
		if retained.Path != "" {
			return record.undoReceipt(), err
		}
		return Receipt{}, err
	}
	ready, err := f.readRetainedOperation(operationOwner(session), record.ID, record.InverseID, record.Output)
	if err != nil {
		return record.undoReceipt(), err
	}
	return record.undoReceipt(), record.commitUndoAt(ctx, workspace, ready.RetainedAt)
}

func (record operationRecord) reverseMove(ctx context.Context, workspace, output *os.Root, name string) (Receipt, error) {
	source, previous, err := record.Source.open()
	if err != nil {
		return Receipt{}, err
	}
	defer source.Close()
	if record.UndoStarted {
		if !record.Result.matchesIdentity(output, name) && record.Result.matchesIdentity(source, previous) {
			if err := record.Result.verify(ctx, source, previous); err != nil {
				return Receipt{}, err
			}
			if err := record.linkMoveInverse(ctx, workspace); err != nil {
				return Receipt{}, err
			}
			return record.undoReceipt(), record.finishMoveUndo(ctx, workspace, output, source)
		}
	}
	if err := record.Result.verify(ctx, output, name); err != nil {
		return Receipt{}, err
	}
	if _, err := source.Lstat(previous); err == nil {
		return Receipt{}, ErrConflict
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Receipt{}, err
	}
	if err := record.linkMoveInverse(ctx, workspace); err != nil {
		return Receipt{}, err
	}
	if err := record.checkUndoLocations(output, source); err != nil {
		return Receipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err := moveUnoccupied(output, name, source, previous); err != nil {
		return Receipt{}, err
	}
	receipt := record.undoReceipt()
	if err := record.Result.verify(context.WithoutCancel(ctx), source, previous); err != nil {
		if !record.Result.matchesIdentity(source, previous) {
			return receipt, err
		}
		if rollback := moveUnoccupied(source, previous, output, name); rollback != nil {
			return receipt, errors.Join(err, rollback)
		}
		return Receipt{}, err
	}
	return receipt, record.finishMoveUndo(ctx, workspace, output, source)
}

func (record *operationRecord) linkMoveInverse(ctx context.Context, workspace *os.Root) error {
	if record.InverseID != "" {
		return nil
	}
	record.InverseID = UndoToken(operationPrefix + rand.Text())
	return record.beginUndo(ctx, workspace)
}

func (record operationRecord) finishMoveUndo(ctx context.Context, workspace, output, source *os.Root) error {
	if err := errors.Join(syncRecoveryDirectory(output), syncRecoveryDirectory(source)); err != nil {
		return err
	}
	finished := max(record.Created, time.Now().UnixNano())
	inverse := operationRecord{
		Version: record.Version, ID: record.InverseID, Workspace: record.Workspace, Action: Move,
		Created: finished, Published: true, UndoOf: record.ID,
		Source: &record.Output, Output: *record.Source, Result: record.Result,
		PeerWorkspace: record.PeerWorkspace, PeerOwnsOutput: record.PeerWorkspace != "" && !record.PeerOwnsOutput,
	}
	if err := writeOperationRecord(context.WithoutCancel(ctx), workspace, inverse, false); err != nil {
		return err
	}
	return record.commitUndoAt(ctx, workspace, finished)
}

func (record operationRecord) readMoveInverse(workspace *os.Root, session *Session, peers ...*Session) (int64, error) {
	if record.InverseID == "" {
		return 0, nil
	}
	inverse, err := readOperationRecord(workspace, session, record.InverseID, peers...)
	if errors.Is(err, ErrUndoUnavailable) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !record.matchesMoveInverse(inverse) {
		return 0, ErrUndoChanged
	}
	if !inverse.Published {
		if inverse.CrossMove == nil {
			return 0, ErrUndoChanged
		}
		return 0, nil
	}
	return inverse.Created, nil
}

func (record operationRecord) matchesMoveInverse(inverse operationRecord) bool {
	if inverse.ID != record.InverseID || inverse.Action != Move || inverse.UndoOf != record.ID ||
		record.Source == nil || inverse.Source == nil || *inverse.Source != record.Output ||
		inverse.Output != *record.Source || inverse.Created < record.Created {
		return false
	}
	if record.CrossMove != nil {
		return inverse.CrossMove != nil && inverse.CrossMove.SourceProof == record.Result &&
			(record.Undone == 0 || inverse.Published && record.Undone == inverse.Created)
	}
	return inverse.CrossMove == nil && inverse.Result == record.Result
}

// Resume cleanup for a Go journal that already recorded an undo stage.
func (f *Files) resumeStagedCreatedEntry(ctx context.Context, session *Session, record operationRecord,
	workspace, output *os.Root, name string) (Receipt, error) {
	receipt := Receipt{Action: Undo, Path: record.Output.absolutePath()}
	stage, err := openRecoveryStage(output, record.Stage, record.StageID)
	if err == nil {
		defer stage.Close()
		if _, err := stage.Lstat(recoveryAsset); err == nil {
			items, err := record.Result.verifiedItems(ctx, stage, recoveryAsset)
			if err != nil {
				return receipt, fmt.Errorf("undo output retained in %s: %w", record.Stage, err)
			}
			return receipt, record.finishUndoStage(ctx, workspace, output, stage, items)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, err
		}
		if record.StageCleanup {
			return receipt, record.finishEmptyUndoStage(ctx, workspace, output, stage)
		}
		if err := removeEmptyRecoveryStage(output, stage, record.Stage, record.StageID); err != nil {
			return Receipt{}, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Receipt{}, err
	} else if record.StageCleanup {
		if err := syncRecoveryDirectory(output); err != nil {
			return receipt, err
		}
		return receipt, record.commitUndo(ctx, workspace)
	}
	if err := record.Result.verify(ctx, output, name); err != nil {
		return Receipt{}, err
	}
	record.Stage, record.StageID = "", ""
	return f.retainCreatedEntry(ctx, session, workspace, record)
}

func (record operationRecord) checkUndoLocations(previousOutput, previousSource *os.Root) error {
	recheck := func(location operationLocation, previous *os.Root) error {
		current, _, err := location.open()
		if err != nil {
			return err
		}
		defer current.Close()
		info, err := previous.Stat(".")
		if err != nil {
			return err
		}
		return checkedIdentity(current, ".", info, false)
	}
	if err := recheck(record.Output, previousOutput); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	if previousSource != nil {
		if err := recheck(*record.Source, previousSource); err != nil {
			return errors.Join(ErrUndoChanged, err)
		}
	}
	return nil
}

func (record *operationRecord) beginUndo(ctx context.Context, workspace *os.Root) error {
	record.UndoStarted = true
	return writeOperationRecord(ctx, workspace, *record, true)
}

func (record operationRecord) commitUndo(ctx context.Context, workspace *os.Root) error {
	return record.commitUndoAt(ctx, workspace, time.Now().UnixNano())
}

func (record operationRecord) commitUndoAt(ctx context.Context, workspace *os.Root, completed int64) error {
	record.Published = true
	record.Undone = max(completed, record.Created)
	return writeOperationRecord(context.WithoutCancel(ctx), workspace, record, true)
}

func (record operationRecord) finishUndoStage(ctx context.Context, workspace, output, stage *os.Root,
	items []undoItem) error {
	ctx = context.WithoutCancel(ctx)
	if !record.StageCleanup {
		if err := errors.Join(syncRecoveryDirectory(stage), syncRecoveryDirectory(output)); err != nil {
			return err
		}
		record.StageCleanup = true
		if err := writeOperationRecord(ctx, workspace, record, true); err != nil {
			return err
		}
	}
	if err := removeOperationSnapshot(ctx, stage, recoveryAsset, items); err != nil {
		return fmt.Errorf("undo output retained in %s: %w", record.Stage, err)
	}
	return record.finishEmptyUndoStage(ctx, workspace, output, stage)
}

func (record operationRecord) finishEmptyUndoStage(ctx context.Context, workspace, output, stage *os.Root) error {
	if err := syncRecoveryDirectory(stage); err != nil {
		return err
	}
	if err := removeEmptyRecoveryStage(output, stage, record.Stage, record.StageID); err != nil {
		return fmt.Errorf("undo output retained in %s: %w", record.Stage, err)
	}
	return record.commitUndo(ctx, workspace)
}

// Remove only the witnessed entries, deepest first, from checked directories.
// A non-empty directory preserves members added after the proof was collected.
func removeOperationSnapshot(ctx context.Context, stage *os.Root, asset string, items []undoItem) error {
	volume, err := recoveryVolume(stage, ".")
	if err != nil {
		return err
	}
	directories := make(map[string]fs.FileInfo)
	for _, item := range items {
		path := filepath.Join(asset, filepath.FromSlash(item.relative))
		if err := checkedIdentity(stage, path, item.info, true); err != nil {
			return errors.Join(ErrUndoChanged, err)
		}
		observed, err := recoveryVolume(stage, path)
		if err != nil || observed != volume {
			return errors.Join(ErrUndoChanged, err)
		}
		if item.info.IsDir() {
			directories[path] = item.info
		}
	}
	var hasher undoFileHasher
	for index := len(items) - 1; index >= 0; index-- {
		item := items[index]
		path := filepath.Join(asset, filepath.FromSlash(item.relative))
		parentPath, name := filepath.Dir(path), filepath.Base(path)
		parent, err := stage.OpenRoot(parentPath)
		if err != nil {
			return errors.Join(ErrUndoChanged, err)
		}
		err = removeOperationItem(ctx, parent, name, volume, directories[parentPath], item, &hasher)
		if err := errors.Join(err, parent.Close()); err != nil {
			return err
		}
	}
	return nil
}

func removeOperationItem(ctx context.Context, parent *os.Root, name, volume string, parentInfo fs.FileInfo,
	item undoItem, hasher *undoFileHasher) error {
	if parentInfo != nil {
		if err := checkedIdentity(parent, ".", parentInfo, false); err != nil {
			return errors.Join(ErrUndoChanged, err)
		}
	}
	if err := verifyOperationRemoval(ctx, parent, name, volume, item, hasher); err != nil {
		return err
	}
	if err := parent.Remove(name); err != nil {
		if errors.Is(err, fs.ErrPermission) && parentInfo != nil && parentInfo.Mode().Perm()&0o200 == 0 {
			return removeFromReadOnlyUndoDirectory(ctx, parent, name, volume, parentInfo, item, hasher)
		}
		return errors.Join(ErrUndoChanged, err)
	}
	return nil
}

func verifyOperationRemoval(ctx context.Context, parent *os.Root, name, volume string,
	item undoItem, hasher *undoFileHasher) error {
	if err := checkedIdentity(parent, name, item.info, !item.info.IsDir()); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	if item.info.Mode().IsRegular() {
		// Query the volume on the same handle that supplies the file digest.
		digest, err := hasher.read(ctx, parent, name, item.info, volume)
		if err != nil || digest != item.digest {
			return errors.Join(ErrUndoChanged, err)
		}
	} else if current, err := recoveryVolume(parent, name); err != nil || current != volume {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := checkedIdentity(parent, name, item.info, !item.info.IsDir()); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	return nil
}

func removeFromReadOnlyUndoDirectory(ctx context.Context, parent *os.Root, name, volume string,
	expected fs.FileInfo, item undoItem, hasher *undoFileHasher) (err error) {
	directory, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	current, err := directory.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(expected, current) || current.Mode() != expected.Mode() {
		return ErrUndoChanged
	}
	currentVolume, err := recoveryMountIdentity(directory)
	if err != nil || currentVolume != volume {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := verifyOperationRemoval(ctx, parent, name, volume, item, hasher); err != nil {
		return err
	}
	mode := current.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if err := directory.Chmod(mode | 0o200); err != nil {
		return err
	}
	// The open handle refers to the checked directory even if removing its
	// child fails. Keep its old mode for the next item or future recovery.
	defer func() { err = errors.Join(err, directory.Chmod(mode)) }()
	if err := checkedIdentity(parent, name, item.info, !item.info.IsDir()); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := parent.Remove(name); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	return nil
}
