package library

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unicode/utf8"
)

const (
	maxReplaceUndoBytes = 192 << 10
	replaceStagePrefix  = ".gasset-replace-"
	replaceCandidate    = "replacement"
	replaceBackup       = "original"
)

type replaceUndoData struct {
	PreviousDigest string `json:"previous_digest"`
	Stage          string `json:"stage,omitempty"`
	StageIdentity  string `json:"stage_identity,omitempty"`
}

func validReplaceBody(body []byte) bool {
	return len(body) <= maxReplaceUndoBytes && utf8.Valid(body) && bytes.IndexByte(body, 0) == -1
}

func replaceBodyDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func writeReplaceBody(ctx context.Context, workspace *os.Root, id UndoToken, body []byte) (string, error) {
	if !validOperationToken(id) || !validReplaceBody(body) {
		return "", ErrUndoUnavailable
	}
	digest := replaceBodyDigest(body)
	err := writeRootFileContext(ctx, workspace, string(id)+".body", func(file *os.File) error {
		_, err := file.Write(body)
		return err
	}, false)
	if errors.Is(err, fs.ErrExist) {
		_, err = readReplaceBody(ctx, workspace, id, digest)
	}
	if err != nil {
		return "", err
	}
	return digest, syncRecoveryDirectory(workspace)
}

func readReplaceBody(ctx context.Context, workspace *os.Root, id UndoToken, digest string) ([]byte, error) {
	if !validOperationToken(id) {
		return nil, ErrUndoUnavailable
	}
	snapshot, err := readSourceSnapshotMatching(ctx, workspace, string(id)+".body", maxReplaceUndoBytes,
		func(_ *os.File, info fs.FileInfo, body []byte) error {
			if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
				return ErrUndoChanged
			}
			if !validReplaceBody(body) || replaceBodyDigest(body) != digest {
				return ErrUndoChanged
			}
			return nil
		})
	if err != nil {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return snapshot.Body, nil
}

func (record operationRecord) knownReplaceInverse(workspace *os.Root, session *Session) (operationRecord, error) {
	if record.InverseID == "" {
		return operationRecord{}, nil
	}
	inverse, err := readOperationRecord(workspace, session, record.InverseID)
	if errors.Is(err, ErrUndoUnavailable) {
		return operationRecord{}, nil
	}
	if err != nil {
		return operationRecord{}, err
	}
	if inverse.Action != Replace || inverse.Replace == nil || inverse.UndoOf != record.ID ||
		inverse.Output != record.Output || inverse.Created < record.Created {
		return operationRecord{}, ErrUndoChanged
	}
	return inverse, nil
}

func (record operationRecord) readReplaceInverse(workspace *os.Root, session *Session) (int64, error) {
	inverse, err := record.knownReplaceInverse(workspace, session)
	if err != nil || !inverse.Published {
		return 0, err
	}
	return inverse.Created, nil
}

func (record operationRecord) reverseReplace(ctx context.Context, session *Session, workspace *os.Root) (Receipt, error) {
	if record.Replace == nil {
		return Receipt{}, ErrUndoUnavailable
	}
	inverse, err := record.knownReplaceInverse(workspace, session)
	if record.Undone != 0 {
		if err == nil && inverse.Published && record.Undone == inverse.Created {
			_ = record.cleanupReplaceStage(ctx, workspace, inverse)
		}
		return record.undoReceipt(), nil
	}
	if err != nil {
		return Receipt{}, err
	}
	if inverse.Published {
		receipt := record.undoReceipt()
		if err := record.commitUndoAt(ctx, workspace, inverse.Created); err != nil {
			return receipt, err
		}
		_ = record.cleanupReplaceStage(ctx, workspace, inverse)
		return receipt, nil
	}
	desired, err := inspectReplaceSidecar(ctx, workspace, record.ID, record.Replace.PreviousDigest)
	if err != nil {
		return Receipt{}, err
	}
	output, name, err := record.Output.open()
	if err != nil {
		return Receipt{}, err
	}
	defer output.Close()
	if record.InverseID == "" {
		if _, err := verifyReplacementFile(ctx, output, name, record.Result); err != nil {
			return Receipt{}, err
		}
	}
	stage, err := record.openReplaceStage(ctx, workspace, output)
	if err != nil {
		return Receipt{}, err
	}
	defer stage.Close()
	if inverse.ID == "" {
		inverse, err = record.prepareReplaceInverseStream(ctx, workspace, output, stage, name, desired.digest, func(file *os.File) error {
			return copyReplacementFile(ctx, file, workspace, string(record.ID)+".body", desired)
		})
		if err != nil {
			return Receipt{}, err
		}
	}
	return record.publishReplaceInverse(ctx, session, workspace, output, stage, name, inverse)
}

func replaceOutputProof(directory *os.Root, name string, info fs.FileInfo, body []byte) (operationProof, error) {
	return proofForOperation(directory, name, []undoItem{{relative: ".", info: info, digest: sha256.Sum256(body)}})
}

func (record *operationRecord) openReplaceStage(ctx context.Context, workspace, output *os.Root) (*os.Root, error) {
	if record.InverseID != "" {
		return openRecoveryStage(output, record.Replace.Stage, record.Replace.StageIdentity)
	}
	data := *record.Replace
	data.Stage = replaceStagePrefix + rand.Text()
	stage, id, err := newRecoveryStage(output, data.Stage)
	if err != nil {
		return nil, err
	}
	data.StageIdentity = id
	if err := syncRecoveryDirectory(output); err != nil {
		_ = removeEmptyRecoveryStage(output, stage, data.Stage, id)
		_ = stage.Close()
		return nil, err
	}
	record.Replace = &data
	record.InverseID = UndoToken(operationPrefix + rand.Text())
	if err := record.beginUndo(ctx, workspace); err != nil {
		_ = stage.Close()
		return nil, err
	}
	return stage, nil
}

func (record operationRecord) prepareReplaceInverse(ctx context.Context, workspace, output, stage *os.Root,
	name string, desired []byte) (operationRecord, error) {
	return record.prepareReplaceInverseStream(ctx, workspace, output, stage, name, replaceBodyDigest(desired), func(file *os.File) error {
		_, err := file.Write(desired)
		return err
	})
}

func (record operationRecord) prepareReplaceInverseStream(ctx context.Context, workspace, output, stage *os.Root,
	name string, desiredDigest string, write func(*os.File) error) (operationRecord, error) {
	current, err := verifyReplacementFile(ctx, output, name, record.Result)
	if err != nil {
		return operationRecord{}, err
	}
	if err := writeReplaceSidecar(ctx, workspace, record.InverseID, output, name, current); err != nil {
		return operationRecord{}, err
	}

	if _, err := stage.Lstat(replaceCandidate); errors.Is(err, fs.ErrNotExist) {
		temporary := replaceStagePrefix + rand.Text()
		if _, err := prepareReplacementFile(stage, temporary, current.info.Mode().Perm(), write); err != nil {
			return operationRecord{}, err
		}
		defer stage.Remove(temporary)
		if err := moveUnoccupied(stage, temporary, stage, replaceCandidate); err != nil {
			return operationRecord{}, err
		}
	} else if err != nil {
		return operationRecord{}, err
	}
	candidate, err := inspectReplacementFile(ctx, stage, replaceCandidate)
	if err != nil || candidate.info.Mode().Perm() != current.info.Mode().Perm() || candidate.digest != desiredDigest {
		return operationRecord{}, errors.Join(ErrUndoChanged, err)
	}
	inverse := operationRecord{
		Version: record.Version, ID: record.InverseID, Workspace: record.Workspace, Action: Replace,
		Created: max(record.Created, time.Now().UnixNano()), UndoOf: record.ID, Output: record.Output,
		Result: candidate.proof, Replace: &replaceUndoData{PreviousDigest: current.digest},
	}
	if err := syncRecoveryDirectory(stage); err != nil {
		return operationRecord{}, err
	}
	return inverse, writeOperationRecord(ctx, workspace, inverse, false)
}

type replacePlacement struct {
	location    operationLocation
	stageName   string
	stageID     string
	before      operationProof
	after       operationProof
	priorDigest string
}

func (record operationRecord) inversePlacement(inverse operationRecord) replacePlacement {
	return replacePlacement{
		location: record.Output, stageName: record.Replace.Stage, stageID: record.Replace.StageIdentity,
		before: record.Result, after: inverse.Result, priorDigest: inverse.Replace.PreviousDigest,
	}
}

func (record operationRecord) publishReplaceInverse(ctx context.Context, session *Session, workspace, output, stage *os.Root,
	name string, inverse operationRecord) (Receipt, error) {
	if _, err := inspectReplaceSidecar(ctx, workspace, inverse.ID, inverse.Replace.PreviousDigest); err != nil {
		return Receipt{}, err
	}
	// Persist both the inverse draft and its link from the forward receipt
	// before exchanging the file. Replay may have loaded unsynced links.
	if err := syncRecoveryDirectory(workspace); err != nil {
		return Receipt{}, err
	}
	moved, err := record.inversePlacement(inverse).publish(ctx, session, output, stage, name)
	if err != nil {
		if moved {
			return record.undoReceipt(), err
		}
		return Receipt{}, err
	}
	return record.finishReplaceInverse(context.WithoutCancel(ctx), workspace, inverse)
}

// publish exchanges the staged and live names. Existing journals whose
// original was already retired use their exclusive publication path.
func (placement replacePlacement) publish(ctx context.Context, session *Session, output, stage *os.Root,
	name string) (bool, error) {
	if err := CheckInstallationWrite(filepath.Join(output.Name(), name)); err != nil {
		return false, err
	}
	_, backupErr := stage.Lstat(replaceBackup)
	if backupErr != nil && !errors.Is(backupErr, fs.ErrNotExist) {
		return false, backupErr
	}
	if placement.after.matchesIdentity(output, name) {
		if backupErr == nil {
			return true, placement.verifyPublication(ctx, output, stage, name)
		}
		return placement.finishExchange(ctx, output, stage, name)
	}

	candidate, err := verifyReplacementFile(ctx, stage, replaceCandidate, placement.after)
	if err != nil {
		return false, errors.Join(err, placement.restoreOriginal(ctx, output, stage, name))
	}
	if backupErr == nil {
		return placement.resumeRetiredReplacement(context.WithoutCancel(ctx), output, stage, name, candidate.info)
	}

	if err := placement.checkExchangeInputs(ctx, session, output, stage, name, candidate.info); err != nil {
		return false, err
	}
	if err := exchangeReplaceEntries(output, name, stage, replaceCandidate); err != nil {
		if !errors.Is(err, ErrAtomicReplaceUnavailable) {
			return false, err
		}
		// Continue with the guarded placement only when the native
		// operation declined without changing either name.
		return placement.publishWithoutExchange(ctx, session, output, stage, name)
	}
	return placement.finishExchange(context.WithoutCancel(ctx), output, stage, name)
}

func (placement replacePlacement) checkExchangeInputs(ctx context.Context, session *Session, output, stage *os.Root,
	name string, candidate fs.FileInfo) error {
	current, err := verifyReplacementFile(ctx, output, name, placement.before)
	if err != nil {
		return err
	}
	if current.digest != placement.priorDigest {
		return ErrUndoChanged
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return err
	}
	if session != nil && session.Context.Err() != nil {
		return session.Context.Err()
	}
	return errors.Join(ctx.Err(), checkedIdentity(output, name, current.info, true),
		checkedIdentity(stage, replaceCandidate, candidate, true))
}

func (placement replacePlacement) publishWithoutExchange(ctx context.Context, session *Session, output, stage *os.Root,
	name string) (bool, error) {
	candidate, err := verifyReplacementFile(ctx, stage, replaceCandidate, placement.after)
	if err != nil {
		return false, err
	}
	if err := placement.checkExchangeInputs(ctx, session, output, stage, name, candidate.info); err != nil {
		return false, err
	}
	if err := moveUnoccupied(output, name, stage, replaceBackup); err != nil {
		return false, err
	}
	return placement.resumeRetiredReplacement(context.WithoutCancel(ctx), output, stage, name, candidate.info)
}

func (placement replacePlacement) finishExchange(ctx context.Context, output, stage *os.Root, name string) (bool, error) {
	if _, err := verifyReplacementFile(ctx, output, name, placement.after); err != nil {
		return false, err
	}
	displaced, err := verifyReplacementFile(ctx, stage, replaceCandidate, placement.before)
	if err != nil || displaced.digest != placement.priorDigest {
		// The entry that was exchanged might have changed between the final
		// read and the syscall. Keep both names occupied and preserve it.
		rolledBack, rollbackErr := placement.rollbackExchange(ctx, output, stage, name)
		return !rolledBack, errors.Join(ErrUndoChanged, err, rollbackErr)
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return true, err
	}
	if err := checkedIdentity(stage, replaceCandidate, displaced.info, true); err != nil {
		return true, errors.Join(ErrUndoChanged, err)
	}
	if err := moveUnoccupied(stage, replaceCandidate, stage, replaceBackup); err != nil {
		return true, err
	}
	return true, placement.verifyPublication(ctx, output, stage, name)
}

func (placement replacePlacement) rollbackExchange(ctx context.Context, output, stage *os.Root, name string) (bool, error) {
	displaced, err := stage.Lstat(replaceCandidate)
	if err != nil {
		return false, err
	}
	live, err := verifyReplacementFile(ctx, output, name, placement.after)
	if err != nil {
		return false, err
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return false, err
	}
	if err := errors.Join(checkedIdentity(stage, replaceCandidate, displaced, true),
		checkedIdentity(output, name, live.info, true)); err != nil {
		return false, errors.Join(ErrUndoChanged, err)
	}
	if err := exchangeReplaceEntries(output, name, stage, replaceCandidate); err != nil {
		return false, err
	}
	return true, errors.Join(syncRecoveryDirectory(output), syncRecoveryDirectory(stage))
}

func (placement replacePlacement) resumeRetiredReplacement(ctx context.Context, output, stage *os.Root,
	name string, candidate fs.FileInfo) (bool, error) {
	if _, err := placement.verifyBackup(ctx, stage); err != nil {
		return false, err
	}
	if err := errors.Join(syncRecoveryDirectory(output), syncRecoveryDirectory(stage)); err != nil {
		return false, err
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return false, err
	}
	if err := checkedIdentity(stage, replaceCandidate, candidate, true); err != nil {
		return false, errors.Join(ErrUndoChanged, err, placement.restoreOriginal(ctx, output, stage, name))
	}
	if err := moveUnoccupied(stage, replaceCandidate, output, name); err != nil {
		return false, errors.Join(err, placement.restoreOriginal(ctx, output, stage, name))
	}
	return true, placement.verifyPublication(ctx, output, stage, name)
}

func (placement replacePlacement) checkLocations(output, stage *os.Root) error {
	current, _, err := placement.location.open()
	if err != nil {
		return err
	}
	defer current.Close()
	outputInfo, err := output.Stat(".")
	if err != nil {
		return err
	}
	if err := checkedIdentity(current, ".", outputInfo, false); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	stageNow, err := openRecoveryStage(current, placement.stageName, placement.stageID)
	if err != nil {
		return err
	}
	defer stageNow.Close()
	info, err := stage.Stat(".")
	if err != nil {
		return err
	}
	return checkedIdentity(stageNow, ".", info, false)
}

func (placement replacePlacement) verifyBackup(ctx context.Context, stage *os.Root) (fs.FileInfo, error) {
	file, err := verifyReplacementFile(ctx, stage, replaceBackup, placement.before)
	if err != nil || file.digest != placement.priorDigest {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return file.info, nil
}

// restoreOriginal rescues a retired source when publication cannot finish.
// The output must still be vacant and the owned backup must match its proof.
func (placement replacePlacement) restoreOriginal(ctx context.Context, output, stage *os.Root, name string) error {
	if ctx.Err() != nil {
		return nil
	}
	if _, err := output.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := stage.Lstat(replaceBackup); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	original, err := placement.verifyBackup(ctx, stage)
	if err != nil {
		return err
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return err
	}
	if err := checkedIdentity(stage, replaceBackup, original, true); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := moveUnoccupied(stage, replaceBackup, output, name); err != nil {
		return err
	}
	return errors.Join(syncRecoveryDirectory(output), syncRecoveryDirectory(stage))
}

func (placement replacePlacement) verifyPublication(ctx context.Context, output, stage *os.Root, name string) error {
	if err := placement.checkLocations(output, stage); err != nil {
		return err
	}
	if _, err := verifyReplacementFile(ctx, output, name, placement.after); err != nil {
		return err
	}
	if _, err := placement.verifyBackup(ctx, stage); err != nil {
		return err
	}
	return errors.Join(syncRecoveryDirectory(output), syncRecoveryDirectory(stage))
}

func (record operationRecord) finishReplaceInverse(ctx context.Context, workspace *os.Root, inverse operationRecord) (Receipt, error) {
	receipt := record.undoReceipt()
	inverse.Created = max(inverse.Created, time.Now().UnixNano())
	inverse.Published = true
	if err := writeOperationRecord(ctx, workspace, inverse, true); err != nil {
		return receipt, err
	}
	if err := record.commitUndoAt(ctx, workspace, inverse.Created); err != nil {
		return receipt, err
	}
	return receipt, record.cleanupReplaceStage(ctx, workspace, inverse)
}

func (record operationRecord) cleanupReplaceStage(ctx context.Context, workspace *os.Root, inverse operationRecord) error {
	return record.inversePlacement(inverse).cleanup(ctx, workspace, inverse.ID)
}

func (placement replacePlacement) cleanup(ctx context.Context, workspace *os.Root, sidecarID UndoToken) error {
	output, _, err := placement.location.open()
	if err != nil {
		return err
	}
	defer output.Close()
	stage, err := openRecoveryStage(output, placement.stageName, placement.stageID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer stage.Close()
	directory, err := stage.Open(".")
	if err != nil {
		return err
	}
	entries, err := directory.Readdirnames(2)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err := errors.Join(err, directory.Close()); err != nil {
		return err
	}
	if len(entries) == 0 {
		return removeEmptyRecoveryStage(output, stage, placement.stageName, placement.stageID)
	}
	if len(entries) != 1 || entries[0] != replaceBackup {
		return ErrUndoChanged
	}
	// The authenticated sidecar must still hold the original bytes before
	// removing the private backup. Cleanup does not access the live file.
	if _, err := inspectReplaceSidecar(ctx, workspace, sidecarID, placement.priorDigest); err != nil {
		return err
	}
	return placement.removeBackup(ctx, output, stage)
}

func (placement replacePlacement) removeBackup(ctx context.Context, output, stage *os.Root) error {
	observed, err := placement.verifyBackup(ctx, stage)
	if err != nil {
		return err
	}
	if err := placement.checkLocations(output, stage); err != nil {
		return err
	}
	if err := checkedIdentity(stage, replaceBackup, observed, true); err != nil {
		return err
	}
	if err := stage.Remove(replaceBackup); err != nil {
		return err
	}
	return removeEmptyRecoveryStage(output, stage, placement.stageName, placement.stageID)
}
