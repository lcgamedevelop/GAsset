package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"
)

func (f *Files) publishCrossVolumeMove(ctx context.Context, session *Session, record operationRecord) (Receipt, error) {
	if err := f.checkRecoveryStorage(record.Source.absolutePath(), true); err != nil {
		f.dropUnpublished(session, record)
		return Receipt{}, err
	}
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	if err := record.prepareCrossVolumeMove(ctx, workspace, true); err != nil {
		stored, readErr := readOperationRecord(workspace, session, record.ID)
		if readErr == nil && stored.CrossMove == nil {
			f.dropUnpublished(session, record)
		}
		if readErr == nil && stored.CrossMove != nil {
			return stored.crossMoveReceipt(""), err
		}
		return Receipt{}, errors.Join(err, readErr)
	}
	return finishCrossVolumeMove(ctx, session, workspace, &record, nil)
}

func crossMovePreparationReceipt(workspace *os.Root, session *Session, id UndoToken) Receipt {
	record, err := readOperationRecord(workspace, session, id)
	if err != nil || record.CrossMove == nil {
		return Receipt{}
	}
	return record.crossMoveReceipt("")
}

func (record operationRecord) crossMoveReceipt(visiblePath string) Receipt {
	action := Move
	if record.UndoOf != "" {
		action = Undo
	}
	receipt := Receipt{Action: action, Path: visiblePath, OperationID: record.ID, PublicationPending: !record.Published}
	if record.Published {
		receipt.Path = record.Output.absolutePath()
		receipt.UndoToken = record.ID
		receipt.CleanupPending = !record.CrossMove.Cleaned
	}
	return receipt
}

// Retry resumes a prepared cross-volume move or transfer replacement within its original workspace.
// The operation's journal supplies both locations and the original proof.
func (f *Files) Retry(ctx context.Context, session *Session, id UndoToken) (Receipt, error) {
	ctx, task, finish := startFileTask(ctx, session, "retry", "")
	defer finish()
	f.write.Lock()
	defer f.write.Unlock()
	task.Update("applying", 0, 0)
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if !validOperationToken(id) {
		return Receipt{}, ErrUndoUnavailable
	}
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, session, id)
	if err == nil && record.Edit != nil && record.Edit.Transfer {
		return record.completeTransferReplacement(ctx, session, workspace)
	}
	if err != nil || record.CrossMove == nil {
		return Receipt{}, errors.Join(ErrUndoUnavailable, err)
	}
	if record.UndoOf == "" {
		return finishCrossVolumeMove(ctx, session, workspace, &record, nil)
	}
	parent, err := record.readCrossMoveParent(workspace, session)
	if err != nil {
		return Receipt{}, err
	}
	return finishCrossVolumeMove(ctx, session, workspace, &record, &parent)
}

func (record operationRecord) readCrossMoveParent(workspace *os.Root, session *Session) (operationRecord, error) {
	parent, err := readOperationRecord(workspace, session, record.UndoOf)
	if err != nil {
		return operationRecord{}, err
	}
	if parent.CrossMove == nil || !parent.Published || !parent.matchesMoveInverse(record) {
		return operationRecord{}, ErrUndoChanged
	}
	return parent, nil
}

func (f *Files) reverseCrossVolumeMove(ctx context.Context, session *Session, workspace *os.Root,
	record operationRecord) (Receipt, error) {
	if record.InverseID == "" {
		target, name, err := record.Source.open()
		if err != nil {
			return Receipt{}, err
		}
		_, probe := target.Lstat(name)
		target.Close()
		if probe == nil {
			return Receipt{}, ErrConflict
		}
		if !errors.Is(probe, fs.ErrNotExist) {
			return Receipt{}, probe
		}
		if !record.CrossMove.Cleaned {
			// The original output can still prove retirement cleanup before an
			// inverse moves it. Keep any unresolved stage in the forward history.
			_, _ = record.resumeCrossVolumeMove(ctx, session, workspace, record.crossMoveReceipt(""))
		}
		if err := record.linkMoveInverse(ctx, workspace); err != nil {
			return Receipt{}, err
		}
	}
	inverse, err := readOperationRecord(workspace, session, record.InverseID)
	if errors.Is(err, ErrUndoUnavailable) {
		if record.Undone != 0 {
			return Receipt{}, ErrUndoChanged
		}
		if _, probe := workspace.Lstat(string(record.InverseID) + ".json"); !errors.Is(probe, fs.ErrNotExist) {
			return Receipt{}, err
		}
		inverse = operationRecord{
			Version: record.Version, ID: record.InverseID, Workspace: record.Workspace, Action: Move,
			Created: max(record.Created, time.Now().UnixNano()), UndoOf: record.ID,
			Source: &record.Output, Output: *record.Source, Result: record.Result,
		}
		if err := f.checkRecoveryStorage(inverse.Source.absolutePath(), true); err != nil {
			return Receipt{}, err
		}
		if err := inverse.prepareCrossVolumeMove(ctx, workspace, false); err != nil {
			return crossMovePreparationReceipt(workspace, session, inverse.ID), err
		}
	} else if err != nil {
		return Receipt{}, err
	}
	if !record.matchesMoveInverse(inverse) {
		return Receipt{}, ErrUndoChanged
	}
	if record.Undone != 0 {
		return inverse.crossMoveReceipt(""), nil
	}
	return finishCrossVolumeMove(ctx, session, workspace, &inverse, &record)
}

func finishCrossVolumeMove(ctx context.Context, session *Session, workspace *os.Root,
	record, parent *operationRecord) (Receipt, error) {
	visible := record.crossMoveReceipt(record.Output.absolutePath())
	result, err := record.resumeCrossVolumeMove(ctx, session, workspace, visible)
	if parent != nil && record.Published && parent.Undone == 0 {
		err = errors.Join(err, parent.commitUndoAt(ctx, workspace, record.Created))
	}
	return record.crossMoveReceipt(result.Path), err
}
