package library

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path"
	"path/filepath"
	"time"
)

type stagedTransferReplacement struct {
	root   *os.Root
	name   string
	id     string
	before replacementFile
	after  replacementFile
}

func stageTransferReplacement(ctx context.Context, output *os.Root, name, oldDigest, newDigest string,
	write func(*os.File) error) (stagedTransferReplacement, error) {
	before, err := inspectReplacementFile(ctx, output, name)
	if err != nil || before.digest != oldDigest {
		return stagedTransferReplacement{}, errors.Join(ErrSourceRevision, err)
	}
	stageName := replaceStagePrefix + rand.Text()
	stage, stageID, err := newRecoveryStage(output, stageName)
	if err != nil {
		return stagedTransferReplacement{}, err
	}
	result := stagedTransferReplacement{root: stage, name: stageName, id: stageID, before: before}
	info, err := prepareReplacementFile(stage, replaceCandidate, before.info.Mode().Perm(), write)
	if err == nil {
		result.after, err = inspectReplacementFile(ctx, stage, replaceCandidate)
	}
	if err != nil || result.after.digest != newDigest {
		if info != nil && checkedIdentity(stage, replaceCandidate, info, true) == nil {
			_ = stage.Remove(replaceCandidate)
		}
		_ = removeEmptyRecoveryStage(output, stage, stageName, stageID)
		_ = stage.Close()
		if err == nil {
			err = ErrSourceRevision
		}
		return stagedTransferReplacement{}, err
	}
	return result, nil
}

func (stage stagedTransferReplacement) discardCandidate(output *os.Root) {
	if checkedIdentity(stage.root, replaceCandidate, stage.after.info, true) == nil {
		_ = stage.root.Remove(replaceCandidate)
	}
	_ = removeEmptyRecoveryStage(output, stage.root, stage.name, stage.id)
}

// TransferReplacementReceipt reconciles a replacement already placed at its
// final path. A staged candidate still needs the caller's normal revision checks.
func (f *Files) TransferReplacementReceipt(ctx context.Context, session *Session, requestKey string) (Receipt, bool, error) {
	if session == nil || requestKey == "" {
		return Receipt{}, false, ErrUndoUnavailable
	}
	f.write.Lock()
	defer f.write.Unlock()
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return Receipt{}, false, err
	}
	defer workspace.Close()
	id := keyedOperationID("transfer-replace-v1", session.Workspace.ID, requestKey)
	record, err := readOperationRecord(workspace, session, id)
	if errors.Is(err, ErrUndoUnavailable) {
		if _, probe := workspace.Lstat(string(id) + ".json"); errors.Is(probe, os.ErrNotExist) {
			return Receipt{}, false, nil
		}
	}
	if err != nil {
		return Receipt{}, false, err
	}
	if record.Edit == nil || !record.Edit.Transfer || record.Edit.RequestDigest != replaceBodyDigest([]byte(requestKey)) {
		return Receipt{}, true, ErrConflict
	}
	if !record.Published {
		output, name, err := record.Output.open()
		if err != nil {
			return Receipt{}, true, err
		}
		placed := record.Result.matchesIdentity(output, name)
		_ = output.Close()
		if !placed {
			return Receipt{}, false, nil
		}
	}
	receipt, err := record.completeTransferReplacement(ctx, session, workspace)
	return receipt, true, err
}

// ReplaceTransfer publishes a verified new revision of a mounted regular file
// and records its previous contents using the existing replacement journal.
func (f *Files) ReplaceTransfer(ctx context.Context, source ImportSource, target ImportTarget,
	oldDigest, newDigest, requestKey string) (Receipt, error) {
	f.write.Lock()
	defer f.write.Unlock()
	session := target.session
	if session == nil || source.info == nil || !source.info.Mode().IsRegular() ||
		!ValidTransferPath(source.Name()) || !validSourceEditRevision(oldDigest) || !validSourceEditRevision(newDigest) ||
		requestKey == "" || !undoRootAllowed(session, target.root) {
		return Receipt{}, ErrUndoUnavailable
	}
	if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
		return Receipt{}, err
	}
	name := source.Name()
	relative := filepath.ToSlash(filepath.Join(target.directory, name))
	if err := CheckInstallationWrite(filepath.Join(target.root.Path, filepath.FromSlash(relative))); err != nil {
		return Receipt{}, err
	}
	mount, err := openPhysicalMount(target.root)
	if err != nil {
		return Receipt{}, err
	}
	defer mount.Close()
	output, ids, err := recoveryParent(mount, filepath.FromSlash(relative))
	if err != nil {
		return Receipt{}, err
	}
	defer output.Close()
	if err := checkedIdentity(output, ".", target.info, false); err != nil {
		return Receipt{}, ErrSourceRevision
	}
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	id := keyedOperationID("transfer-replace-v1", session.Workspace.ID, requestKey)
	requestDigest := replaceBodyDigest([]byte(requestKey))
	inputDigest := replaceBodyDigest([]byte(oldDigest + newDigest))
	location := operationLocation{Root: Root{ID: target.root.ID, Path: target.root.Path}, Relative: relative, Mount: ids.mount, Parent: ids.parent}
	previous, err := readOperationRecord(workspace, session, id)
	if err == nil {
		if previous.Edit == nil || !previous.Edit.Transfer || previous.Output != location ||
			previous.Edit.RequestDigest != requestDigest || previous.Edit.InputDigest != inputDigest {
			return Receipt{}, ErrConflict
		}
		return previous.completeTransferReplacement(ctx, session, workspace)
	}
	if !errors.Is(err, ErrUndoUnavailable) {
		return Receipt{}, err
	}
	if _, err := workspace.Lstat(string(id) + ".json"); !errors.Is(err, os.ErrNotExist) {
		return Receipt{}, ErrUndoUnavailable
	}
	stage, err := stageTransferReplacement(ctx, output, name, oldDigest, newDigest, func(file *os.File) error {
		return source.ReadRegular(ctx, func(input *os.File, size int64) error {
			return CopyTransferPayload(ctx, file, input, size, false)
		})
	})
	if err != nil {
		return Receipt{}, err
	}
	defer stage.root.Close()
	registered := false
	defer func() {
		if !registered {
			stage.discardCandidate(output)
		}
	}()
	if err := writeReplaceSidecar(ctx, workspace, id, output, name, stage.before); err != nil {
		return Receipt{}, err
	}
	if err := errors.Join(syncRecoveryDirectory(stage.root), syncRecoveryDirectory(output)); err != nil {
		return Receipt{}, err
	}
	record := operationRecord{
		Version: 1, ID: id, Workspace: session.Workspace.ID, Action: Replace, Created: time.Now().UnixNano(), Result: stage.after.proof,
		Output:  location,
		Replace: &replaceUndoData{PreviousDigest: oldDigest},
		Edit: &sourceEditData{Before: stage.before.proof, AfterRevision: stage.after.proof.Digest,
			RequestDigest: requestDigest, InputDigest: inputDigest, Stage: stage.name, StageIdentity: stage.id, Transfer: true},
	}
	// Preserve the private stage if the durable draft may already be visible.
	registered = true
	if err := writeOperationRecord(ctx, workspace, record, false); err != nil {
		return Receipt{}, err
	}
	return record.completeTransferReplacement(ctx, session, workspace)
}

func (record operationRecord) completeTransferReplacement(ctx context.Context, session *Session, workspace *os.Root) (Receipt, error) {
	placement := record.editPlacement()
	receipt := Receipt{Action: Replace, Path: record.Output.absolutePath(), OperationID: record.ID, UndoToken: record.ID}
	if !record.Published {
		published, err := record.publishWorkspaceEdit(ctx, session, workspace, placement)
		if !published {
			return Receipt{}, err
		}
		if err != nil {
			receipt.PublicationPending = true
			return receipt, err
		}
	}
	_ = placement.cleanup(context.WithoutCancel(ctx), workspace, record.ID)
	return receipt, nil
}

// ReplaceFile writes a verified revision into the selected local folder.
func (d *TransferDestination) ReplaceFile(ctx context.Context, relative, parentIdentity, oldDigest, newDigest string,
	write func(*os.File) error) (string, error) {
	if err := CheckInstallationWrite(filepath.Join(d.Path(), filepath.FromSlash(relative))); err != nil {
		return "", err
	}
	parent, name, err := d.parent(relative)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if err := d.verifyParent(relative, parentIdentity, parent); err != nil {
		return "", err
	}
	physical, err := filepath.EvalSymlinks(d.root.Name())
	if err != nil {
		return "", err
	}
	selected, ids, err := recoveryParent(d.root, filepath.FromSlash(relative))
	if err != nil {
		return "", err
	}
	_ = selected.Close()
	if ids.parent != parentIdentity {
		return "", ErrSourceRevision
	}
	stage, err := stageTransferReplacement(ctx, parent, name, oldDigest, newDigest, write)
	if err != nil {
		return "", err
	}
	defer stage.root.Close()
	placement := replacePlacement{
		location:  operationLocation{Root: Root{Path: physical}, Relative: relative, Mount: ids.mount, Parent: ids.parent},
		stageName: stage.name, stageID: stage.id, before: stage.before.proof, after: stage.after.proof, priorDigest: oldDigest,
	}
	published, err := placement.publish(ctx, nil, parent, stage.root, name)
	if !published {
		stage.discardCandidate(parent)
		return "", err
	}
	if err != nil {
		if _, verifyErr := verifyReplacementFile(context.WithoutCancel(ctx), parent, name, stage.after.proof); verifyErr != nil {
			return "", errors.Join(err, verifyErr)
		}
		return path.Join(path.Dir(relative), name), err
	}
	_ = placement.removeBackup(context.WithoutCancel(ctx), parent, stage.root)
	return relative, nil
}
