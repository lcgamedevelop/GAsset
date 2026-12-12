package library

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type sourceEditData struct {
	Before        operationProof `json:"before"`
	AfterRevision string         `json:"after_revision"`
	RequestDigest string         `json:"request_digest"`
	InputDigest   string         `json:"input_digest"`
	Stage         string         `json:"stage"`
	StageIdentity string         `json:"stage_identity"`
	ResourceID    int64          `json:"resource_id,omitempty"`
	Transfer      bool           `json:"transfer,omitempty"`
}

func (edit sourceEditData) valid() bool {
	suffix, ok := strings.CutPrefix(edit.Stage, replaceStagePrefix)
	return ok && validOperationToken(UndoToken(operationPrefix+suffix)) &&
		edit.StageIdentity != "" && edit.Before.valid() && validSourceEditRevision(edit.AfterRevision) &&
		validSourceEditRevision(edit.RequestDigest) && validSourceEditRevision(edit.InputDigest) && edit.ResourceID >= 0
}

func validSourceEditRevision(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func sourceEditID(session *Session, requestKey string) UndoToken {
	return keyedOperationID("source-edit-v1", session.Workspace.ID, requestKey)
}

func sourceEditInputDigest(revision string, body []byte) string {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%s\x00%s", revision, replaceBodyDigest(body))
	return hex.EncodeToString(digest.Sum(nil))
}

type sourceEditTarget struct {
	root        Root
	relative    string
	resourceID  int64
	inputDigest string
	replayOnly  bool
	authorize   func() error
}

var errSourceEditUnprepared = errors.New("the source edit has not been prepared")

// ReplaceWorkspaceSource saves workspace text with a durable receipt. An
// identical request replays that receipt and revision, including after undo.
func (f *Files) ReplaceWorkspaceSource(ctx context.Context, session *Session, root Root,
	relative, revision string, body []byte, limit int, requestKey string) (SourceSnapshot, error) {
	target := sourceEditTarget{root: root, relative: relative}
	return f.replaceWorkspaceSource(ctx, session, target, revision, body, limit, requestKey, nil)
}

// ReplaceIndexedWorkspaceSource binds a text edit to the indexed resource used
// to admit it. A retry can finish the recorded edit while its path is absent.
func (f *Files) ReplaceIndexedWorkspaceSource(ctx context.Context, session *Session, resourceID int64,
	revision string, body []byte, limit int, requestKey string, validate func(Root, string) error) (SourceSnapshot, error) {
	if resourceID <= 0 {
		return SourceSnapshot{}, ErrUndoUnavailable
	}
	return f.replaceWorkspaceSource(ctx, session, sourceEditTarget{resourceID: resourceID}, revision, body, limit, requestKey, validate)
}

// TransformIndexedWorkspaceSource replaces an indexed source with an edit
// prepared from its exact revision. The fingerprint names the request before
// transformation and must cover its operation, parameters and replacement.
// A durable replay bypasses the transform. The result contains the revision
// and receipt, with no source body.
func (f *Files) TransformIndexedWorkspaceSource(ctx context.Context, session *Session, resourceID int64,
	revision string, fingerprint [sha256.Size]byte, limit int, requestKey string,
	authorize func() error, transform func(Root, string, []byte) ([]byte, error)) (SourceSnapshot, error) {
	if resourceID <= 0 || transform == nil {
		return SourceSnapshot{}, ErrUndoUnavailable
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "transform-v1\x00%s\x00%x", revision, fingerprint))
	target := sourceEditTarget{resourceID: resourceID, inputDigest: hex.EncodeToString(sum[:]), replayOnly: true, authorize: authorize}
	replay, err := f.replaceWorkspaceSource(ctx, session, target, revision, nil, limit, requestKey, nil)
	if !errors.Is(err, errSourceEditUnprepared) {
		return replay, err
	}
	indexed, err := indexedSourceEditTarget(ctx, session, resourceID)
	if err != nil {
		return SourceSnapshot{}, err
	}
	snapshot, err := indexed.root.ReadSourceSnapshot(ctx, indexed.relative, min(limit, maxReplaceUndoBytes))
	if err != nil {
		return SourceSnapshot{}, err
	}
	if snapshot.Revision != revision {
		return SourceSnapshot{}, ErrSourceRevision
	}
	candidate, err := transform(indexed.root, indexed.relative, snapshot.Body)
	if err != nil {
		return SourceSnapshot{}, err
	}
	target.replayOnly = false
	saved, err := f.replaceWorkspaceSource(ctx, session, target, revision, candidate, limit, requestKey,
		func(root Root, relative string) error {
			if root.ID != indexed.root.ID || root.Path != indexed.root.Path || relative != indexed.relative {
				return ErrSourceRevision
			}
			return nil
		})
	saved.Body = nil
	return saved, err
}

func (f *Files) replaceWorkspaceSource(ctx context.Context, session *Session, target sourceEditTarget,
	revision string, body []byte, limit int, requestKey string, validate func(Root, string) error) (SourceSnapshot, error) {
	f.write.Lock()
	defer f.write.Unlock()
	if err := ctx.Err(); err != nil {
		return SourceSnapshot{}, err
	}
	if session == nil || session.Context.Err() != nil || target.resourceID == 0 && !undoRootAllowed(session, target.root) {
		return SourceSnapshot{}, ErrUndoUnavailable
	}
	if len(body) > limit || limit < 1 || !validReplaceBody(body) || !validSourceEditRevision(revision) ||
		len(requestKey) == 0 || len(requestKey) > 128 {
		return SourceSnapshot{}, errors.New("invalid source revision, path, text or size")
	}
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer workspace.Close()
	id := sourceEditID(session, requestKey)
	record, err := readOperationRecord(workspace, session, id)
	isNew := errors.Is(err, ErrUndoUnavailable)
	if isNew {
		if _, err := workspace.Lstat(string(id) + ".json"); !errors.Is(err, fs.ErrNotExist) {
			return SourceSnapshot{}, ErrUndoUnavailable
		}
		if target.replayOnly {
			return SourceSnapshot{}, errSourceEditUnprepared
		}
	} else if err != nil {
		return SourceSnapshot{}, err
	}
	if target.resourceID > 0 {
		if record.Edit != nil && record.Edit.ResourceID > 0 {
			if target.resourceID != record.Edit.ResourceID {
				return SourceSnapshot{}, sourceEditRequestConflict()
			}
			target.root, target.relative = record.Output.Root, record.Output.Relative
		} else {
			// Older unbound records continue to require the original catalog
			// route. They cannot bypass an absent or changed indexed resource.
			indexed, err := indexedSourceEditTarget(ctx, session, target.resourceID)
			if err != nil {
				return SourceSnapshot{}, err
			}
			target.root, target.relative = indexed.root, indexed.relative
		}
	}
	if !undoRootAllowed(session, target.root) {
		return SourceSnapshot{}, ErrUndoUnavailable
	}
	if target.relative == "" || !ValidTransferPath(target.relative) {
		return SourceSnapshot{}, errors.New("invalid source revision, path, text or size")
	}
	if isNew {
		if target.authorize != nil {
			if err := target.authorize(); err != nil {
				return SourceSnapshot{}, err
			}
		}
		if validate != nil {
			if err := validate(target.root, target.relative); err != nil {
				return SourceSnapshot{}, err
			}
		}
		record, err = f.prepareWorkspaceEditTarget(ctx, session, workspace, target, revision, body, limit, requestKey, id)
		if err != nil {
			return SourceSnapshot{}, err
		}
	} else if record.Edit != nil && record.Edit.ResourceID == 0 && validate != nil {
		if err := validate(target.root, target.relative); err != nil {
			return SourceSnapshot{}, err
		}
	}
	if record.Action != Replace || record.Edit == nil || record.Replace == nil {
		return SourceSnapshot{}, ErrUndoUnavailable
	}
	expectedDigest := target.inputDigest
	if expectedDigest == "" {
		expectedDigest = sourceEditInputDigest(revision, body)
	}
	if record.Output.Root.ID != target.root.ID || record.Output.Root.Path != target.root.Path ||
		record.Output.Relative != target.relative || record.Edit.ResourceID > 0 && record.Edit.ResourceID != target.resourceID ||
		record.Edit.RequestDigest != replaceBodyDigest([]byte(requestKey)) ||
		record.Edit.InputDigest != expectedDigest {
		return SourceSnapshot{}, sourceEditRequestConflict()
	}

	placement := record.editPlacement()
	receipt := Receipt{Action: Replace, Path: record.Output.absolutePath(), OperationID: record.ID, UndoToken: record.ID}
	saved := SourceSnapshot{Revision: record.Edit.AfterRevision, Body: body, Receipt: &receipt}
	if !record.Published {
		if target.authorize != nil {
			if err := target.authorize(); err != nil {
				return SourceSnapshot{}, err
			}
		}
		published, err := record.publishWorkspaceEdit(ctx, session, workspace, placement)
		if err != nil {
			if published {
				return saved, err
			}
			return SourceSnapshot{}, err
		}
	}
	// The published receipt remains authoritative after a newer edit or undo.
	// Retry cleanup solely in the known private stage, even after publication.
	_ = placement.cleanup(context.WithoutCancel(ctx), workspace, record.ID)
	return saved, nil
}

func sourceEditRequestConflict() error {
	return errors.Join(ErrConflict, errors.New("the source edit request key was used with different input"))
}

func indexedSourceEditTarget(ctx context.Context, session *Session, resourceID int64) (sourceEditTarget, error) {
	entry, err := session.Catalog.Find(ctx, resourceID)
	if err != nil {
		return sourceEditTarget{}, err
	}
	if entry.Directory || entry.Symlink {
		return sourceEditTarget{}, errors.New("expected an indexed regular file")
	}
	for _, root := range session.Workspace.Roots {
		if root.ID == entry.RootID {
			return sourceEditTarget{root: root, relative: entry.Relative, resourceID: resourceID}, nil
		}
	}
	return sourceEditTarget{}, ErrUndoUnavailable
}

func (f *Files) prepareWorkspaceEditTarget(ctx context.Context, session *Session, workspace *os.Root, target sourceEditTarget,
	revision string, body []byte, limit int, requestKey string, id UndoToken) (operationRecord, error) {
	root, relative := target.root, target.relative
	if err := CheckInstallationWrite(filepath.Join(root.Path, filepath.FromSlash(relative))); err != nil {
		return operationRecord{}, err
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		return operationRecord{}, err
	}
	defer mount.Close()
	native := filepath.FromSlash(relative)
	output, identity, err := recoveryParent(mount, native)
	if err != nil {
		return operationRecord{}, err
	}
	defer output.Close()
	name := filepath.Base(native)
	var before operationProof
	var mode fs.FileMode
	snapshot, err := readSourceSnapshotMatching(ctx, output, name, min(limit, maxReplaceUndoBytes),
		func(_ *os.File, info fs.FileInfo, previous []byte) error {
			mode = info.Mode().Perm()
			if !validReplaceBody(previous) {
				return errors.New("source is outside the retained text format")
			}
			var err error
			before, err = replaceOutputProof(output, name, info, previous)
			return err
		})
	if err != nil {
		return operationRecord{}, err
	}
	if snapshot.Revision != revision {
		return operationRecord{}, ErrSourceRevision
	}
	previous, err := writeReplaceBody(ctx, workspace, id, snapshot.Body)
	if err != nil {
		return operationRecord{}, err
	}
	stageName := replaceStagePrefix + rand.Text()
	stage, stageID, err := newRecoveryStage(output, stageName)
	if err != nil {
		return operationRecord{}, err
	}
	defer stage.Close()
	var prepared fs.FileInfo
	var recording bool
	defer func() {
		if !recording {
			cleanUnrecordedEditStage(context.WithoutCancel(ctx), output, stage, stageName, stageID, prepared, body)
		}
	}()
	prepared, err = prepareSourceReplacement(stage, replaceCandidate, mode, body)
	if err != nil {
		return operationRecord{}, err
	}
	after, err := replaceOutputProof(stage, replaceCandidate, prepared, body)
	if err != nil {
		return operationRecord{}, err
	}
	if err := errors.Join(syncRecoveryDirectory(stage), syncRecoveryDirectory(output)); err != nil {
		return operationRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return operationRecord{}, err
	}
	inputDigest := target.inputDigest
	if inputDigest == "" {
		inputDigest = sourceEditInputDigest(revision, body)
	}
	record := operationRecord{
		Version: 1, ID: id, Workspace: session.Workspace.ID, Action: Replace,
		Created: time.Now().UnixNano(), Result: after,
		Output:  operationLocation{Root: Root{ID: root.ID, Path: root.Path}, Relative: relative, Mount: identity.mount, Parent: identity.parent},
		Replace: &replaceUndoData{PreviousDigest: previous},
		Edit: &sourceEditData{
			Before: before, AfterRevision: sourceSnapshot(prepared, body).Revision,
			RequestDigest: replaceBodyDigest([]byte(requestKey)), InputDigest: inputDigest,
			Stage: stageName, StageIdentity: stageID, ResourceID: target.resourceID,
		},
	}
	// Writing the record can publish its name before the final sync fails.
	// Preserve the owned stage after any attempt to register the record.
	recording = true
	return record, writeOperationRecord(ctx, workspace, record, false)
}

func cleanUnrecordedEditStage(ctx context.Context, output, stage *os.Root, stageName, stageID string,
	prepared fs.FileInfo, body []byte) {
	if prepared != nil {
		_, err := readSourceSnapshotMatching(ctx, stage, replaceCandidate, maxReplaceUndoBytes,
			func(_ *os.File, current fs.FileInfo, currentBody []byte) error {
				if !sameSource(prepared, current) || current.Mode() != prepared.Mode() || !bytes.Equal(currentBody, body) {
					return ErrUndoChanged
				}
				return nil
			})
		if err != nil || checkedIdentity(stage, replaceCandidate, prepared, true) != nil {
			return
		}
		if err := stage.Remove(replaceCandidate); err != nil {
			return
		}
	}
	_ = removeEmptyRecoveryStage(output, stage, stageName, stageID)
}

func (record operationRecord) editPlacement() replacePlacement {
	return replacePlacement{
		location: record.Output, stageName: record.Edit.Stage, stageID: record.Edit.StageIdentity,
		before: record.Edit.Before, after: record.Result, priorDigest: record.Replace.PreviousDigest,
	}
}

func (record operationRecord) publishWorkspaceEdit(ctx context.Context, session *Session, workspace *os.Root,
	placement replacePlacement) (bool, error) {
	if _, err := inspectReplaceSidecar(ctx, workspace, record.ID, record.Replace.PreviousDigest); err != nil {
		return false, err
	}
	// An earlier journal write can link the draft before its directory
	// sync fails. A readable draft is not enough to publish a source edit.
	if err := syncRecoveryDirectory(workspace); err != nil {
		return false, err
	}
	output, name, err := record.Output.open()
	if err != nil {
		return false, err
	}
	defer output.Close()
	stage, err := openRecoveryStage(output, placement.stageName, placement.stageID)
	if err != nil {
		return false, err
	}
	defer stage.Close()
	if moved, err := placement.publish(ctx, session, output, stage, name); err != nil {
		// A directory sync may fail after the output was already placed.
		// Report the reserved receipt only when the exact output is present.
		if moved && placement.checkLocations(output, stage) == nil {
			if _, verifyErr := verifyReplacementFile(context.WithoutCancel(ctx), output, name, record.Result); verifyErr == nil {
				return true, err
			}
		}
		return false, errors.Join(ErrSourceRevision, err)
	}
	record.Published = true
	record.Created = max(record.Created, time.Now().UnixNano())
	return true, writeOperationRecord(context.WithoutCancel(ctx), workspace, record, true)
}
