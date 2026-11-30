package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type publicationRequest struct {
	id          UndoToken
	intent      string
	inspectOnly bool
	peer        *Session
}

type publicationDraft struct {
	Intent string `json:"intent"`
	Stage  string `json:"stage"`
}

func (draft publicationDraft) valid(action Action) bool {
	if !validSourceEditRevision(draft.Intent) {
		return false
	}
	place := draft.Stage
	switch action {
	case Copy:
		directory, name := path.Split(place)
		if name != recoveryAsset {
			return false
		}
		place = strings.TrimSuffix(directory, "/")
	case NewFolder:
	case Move:
		return place == ""
	default:
		return false
	}
	suffix, ok := strings.CutPrefix(place, ".gasset-")
	return ok && validOperationToken(UndoToken(operationPrefix+suffix))
}

func newPublicationRequest(session *Session, key string, action Action, root Root, directory, name string,
	keepBoth bool, proof string) *publicationRequest {
	if session == nil {
		return nil
	}
	parameters := struct {
		Action                 Action
		Root                   Root
		Directory, Name, Proof string
		KeepBoth               bool
	}{action, root, directory, name, proof, keepBoth}
	body, _ := json.Marshal(parameters)
	digest := sha256.Sum256(body)
	return &publicationRequest{id: keyedOperationID("file-publication-v1", session.Workspace.ID, key), intent: hex.EncodeToString(digest[:])}
}

// PublicationReceipt returns the original outcome of a keyed publication.
// An interrupted draft is reconciled when its recorded output is already live.
func (f *Files) PublicationReceipt(ctx context.Context, session *Session, key string) (Receipt, bool, error) {
	if session == nil || key == "" {
		return Receipt{}, false, ErrUndoUnavailable
	}
	f.write.Lock()
	defer f.write.Unlock()
	return f.resumePublication(ctx, session, &publicationRequest{id: keyedOperationID("file-publication-v1", session.Workspace.ID, key), inspectOnly: true})
}

func (f *Files) resumePublication(ctx context.Context, session *Session, request *publicationRequest) (Receipt, bool, error) {
	if request == nil {
		return Receipt{}, false, ErrUndoUnavailable
	}
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return Receipt{}, false, err
	}
	defer workspace.Close()
	var peers []*Session
	if request.peer != nil {
		peers = append(peers, request.peer)
	}
	record, err := readOperationRecord(workspace, session, request.id, peers...)
	if errors.Is(err, ErrUndoUnavailable) {
		_, probe := workspace.Lstat(string(request.id) + ".json")
		if errors.Is(probe, fs.ErrNotExist) {
			return Receipt{}, false, nil
		}
	}
	if err != nil {
		return Receipt{}, false, err
	}
	if record.Publication == nil || request.intent != "" && record.Publication.Intent != request.intent {
		return Receipt{}, true, ErrConflict
	}
	if record.CrossMove != nil {
		if !request.inspectOnly {
			result, err := finishCrossVolumeMove(ctx, session, workspace, &record, nil)
			return result, true, err
		}
		if record.Published {
			return record.crossMoveReceipt(""), true, nil
		}
		output, name, err := record.Output.open()
		if err != nil {
			return Receipt{}, false, err
		}
		defer output.Close()
		if err := record.Result.verify(ctx, output, name); err != nil {
			return Receipt{}, false, err
		}
		receipt := record.crossMoveReceipt(record.Output.absolutePath())
		receipt.CleanupPending = true
		return receipt, true, nil
	}
	receipt := Receipt{Action: record.Action, Path: record.Output.absolutePath(), OperationID: record.ID, UndoToken: record.ID}
	if record.Action == NewFolder {
		receipt.DirectoryIdentity = record.Result.Identity
	}
	if record.Published {
		return receipt, true, nil
	}
	output, name, err := record.Output.open()
	if err != nil {
		return Receipt{}, true, err
	}
	defer output.Close()
	if !record.Result.matchesIdentity(output, name) {
		if request.inspectOnly {
			return Receipt{}, false, nil
		}
		if _, err := output.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, true, errors.Join(ErrConflict, err)
		}
		input, stage := output, filepath.FromSlash(record.Publication.Stage)
		if record.Action == Move {
			input, stage, err = record.Source.open()
			if err != nil {
				return Receipt{}, true, err
			}
			defer input.Close()
		}
		if base := filepath.Dir(stage); base != "." && record.Action != Move {
			if err := verifyScanDirectory(output, filepath.ToSlash(base)); err != nil {
				return Receipt{}, true, err
			}
		}
		if err := record.Result.verify(ctx, input, stage); err != nil {
			return Receipt{}, true, err
		}
		if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
			return Receipt{}, true, err
		}
		if request.peer != nil && request.peer.Context.Err() != nil {
			return Receipt{}, true, request.peer.Context.Err()
		}
		if err := checkPublicationGuard(ctx); err != nil {
			return Receipt{}, true, err
		}
		if err := moveUnoccupied(input, stage, output, name); err != nil {
			return Receipt{}, true, err
		}
		if base := filepath.Dir(stage); base != "." && record.Action != Move {
			_ = output.Remove(base)
		}
	}
	if err := record.Result.verify(context.WithoutCancel(ctx), output, name); err != nil {
		return receipt, true, err
	}
	receipt, err = f.completeOperation(ctx, session, record, receipt)
	return receipt, true, err
}

// RetireAfterPublication checks the exact committed destination while the
// source retirement and other application writes share the file-service lock.
func (f *Files) RetireAfterPublication(ctx context.Context, source ImportSource, target ImportTarget,
	receipt Receipt, proof string) (Receipt, error) {
	f.write.Lock()
	defer f.write.Unlock()
	if source.session == nil || target.session == nil || source.info == nil || target.info == nil || !validOperationToken(receipt.OperationID) ||
		os.SameFile(source.parent.info, target.info) {
		return Receipt{}, ErrSourceRevision
	}
	workspace, err := f.openRecovery(target.session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, target.session, receipt.OperationID)
	if err != nil || !record.Published || record.Undone != 0 || record.Output.absolutePath() != receipt.Path {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	verify := func() error {
		output, name, err := record.Output.open()
		if err != nil {
			return err
		}
		defer output.Close()
		return record.Result.verify(ctx, output, name)
	}
	return f.retireVerifiedLocked(ctx, source, proof, verify)
}

// UndoWorkspaceMove uses both live workspace scopes to reverse a native move.
func (f *Files) UndoWorkspaceMove(ctx context.Context, source, destination ImportTarget, id UndoToken) (Receipt, error) {
	if source.session == nil || destination.session == nil || source.session == destination.session || !validOperationToken(id) {
		return Receipt{}, ErrUndoUnavailable
	}
	f.write.Lock()
	defer f.write.Unlock()
	workspace, err := f.openRecovery(destination.session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	record, err := readOperationRecord(workspace, destination.session, id, source.session)
	if err != nil || record.PeerWorkspace != source.session.Workspace.ID || record.Action != Move {
		return Receipt{}, errors.Join(ErrUndoUnavailable, err)
	}
	from, to := *record.Source, record.Output
	if record.PeerOwnsOutput {
		from, to = to, from
	}
	if !matchesMoveParent(from, source) || !matchesMoveParent(to, destination) {
		return Receipt{}, ErrUndoUnavailable
	}
	if !record.Published {
		if _, found, err := f.resumePublication(ctx, destination.session, &publicationRequest{id: id, inspectOnly: true, peer: source.session}); !found || err != nil {
			return Receipt{}, errors.Join(ErrUndoUnavailable, err)
		}
		record, err = readOperationRecord(workspace, destination.session, id, source.session)
		if err != nil {
			return Receipt{}, err
		}
	}
	if record.Undone != 0 {
		return record.undoReceipt(), nil
	}
	finished, err := record.readMoveInverse(workspace, destination.session, source.session)
	if err != nil {
		return Receipt{}, err
	}
	if finished != 0 {
		return record.undoReceipt(), record.commitUndoAt(ctx, workspace, finished)
	}
	output, name, err := record.Output.open()
	if err != nil {
		return Receipt{}, err
	}
	defer output.Close()
	return record.reverseMove(ctx, workspace, output, name)
}

func matchesMoveParent(location operationLocation, target ImportTarget) bool {
	return location.Root.ID == target.root.ID && filepath.Dir(filepath.FromSlash(location.Relative)) == target.directory
}
