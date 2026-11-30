package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const operationPrefix = "operation-"

type operationLocation struct {
	Root     Root   `json:"root"`
	Relative string `json:"relative"`
	Mount    string `json:"mount"`
	Parent   string `json:"parent"`
}

type operationProof struct {
	Identity string `json:"identity"`
	Digest   string `json:"digest"`
}

type operationRecord struct {
	Version        int                  `json:"version"`
	ID             UndoToken            `json:"id"`
	Workspace      string               `json:"workspace"`
	Action         Action               `json:"action"`
	Created        int64                `json:"created"`
	Published      bool                 `json:"published,omitempty"`
	UndoStarted    bool                 `json:"undo_started,omitempty"`
	Undone         int64                `json:"undone,omitempty"`
	InverseID      UndoToken            `json:"inverse_id,omitempty"`
	UndoOf         UndoToken            `json:"undo_of,omitempty"`
	Source         *operationLocation   `json:"source,omitempty"`
	ExternalSource bool                 `json:"external_source,omitempty"`
	Output         operationLocation    `json:"output"`
	Result         operationProof       `json:"result"`
	Stage          string               `json:"stage,omitempty"`
	StageID        string               `json:"stage_identity,omitempty"`
	StageCleanup   bool                 `json:"stage_cleanup,omitempty"`
	Replace        *replaceUndoData     `json:"replace,omitempty"`
	Edit           *sourceEditData      `json:"source_edit,omitempty"`
	WriteRequest   *fileWriteData       `json:"write_request,omitempty"`
	CrossMove      *crossVolumeMoveData `json:"cross_move,omitempty"`
	Publication    *publicationDraft    `json:"publication,omitempty"`
	PeerWorkspace  string               `json:"peer_workspace,omitempty"`
	PeerOwnsOutput bool                 `json:"peer_owns_output,omitempty"`
}

type operationHistoryRow struct {
	ID                 UndoToken
	Action             Action
	CreatedAt          int64
	UndoneAt           int64
	OutputRootID       string
	OutputPath         string
	SourceRootID       string
	SourcePath         string
	UndoAvailable      bool
	UndoPublished      bool
	UndoPending        bool
	PublicationPending bool
	CleanupPending     bool
	InverseID          UndoToken
	UndoOf             UndoToken
}

func validOperationToken(token UndoToken) bool {
	value, ok := strings.CutPrefix(string(token), operationPrefix)
	return ok && validRecoveryToken(UndoToken(recoveryPrefix+value))
}

func keyedOperationID(domain, workspace, key string) UndoToken {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%s\x00%q\x00%q", domain, workspace, key)
	return UndoToken(operationPrefix + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest.Sum(nil)))
}

func durableOperationAction(action Action) bool {
	switch action {
	case NewFolder, Rename, Copy, Move, Write, Replace, Restore:
		return true
	default:
		return false
	}
}

func fileOperationHasSource(action Action) bool {
	return action == Copy || action == Move || action == Rename
}

func (location undoLocation) operationLocation() (operationLocation, error) {
	if location.mount == nil || location.parent == nil {
		return operationLocation{}, ErrUndoUnavailable
	}
	mount, err := openPhysicalMount(location.root)
	if err != nil {
		return operationLocation{}, err
	}
	defer mount.Close()
	if err := checkedIdentity(mount, ".", location.mount, false); err != nil {
		return operationLocation{}, err
	}
	parent, ids, err := recoveryParent(mount, filepath.FromSlash(location.relative))
	if err != nil {
		return operationLocation{}, err
	}
	defer parent.Close()
	if err := checkedIdentity(parent, ".", location.parent, false); err != nil {
		return operationLocation{}, err
	}
	return operationLocation{Root: location.root, Relative: location.relative, Mount: ids.mount, Parent: ids.parent}, nil
}

func (location operationLocation) valid() bool {
	return location.pathValid() && location.Mount != "" && location.Parent != ""
}

func (location operationLocation) pathValid() bool {
	return filepath.IsAbs(location.Root.Path) && location.Root.ID != "" &&
		location.Relative != "" && ValidTransferPath(location.Relative)
}

func (location operationLocation) open() (*os.Root, string, error) {
	mount, err := openPhysicalMount(location.Root)
	if err != nil {
		return nil, "", errors.Join(ErrUndoChanged, err)
	}
	defer mount.Close()
	relative := filepath.FromSlash(location.Relative)
	parent, ids, err := recoveryParent(mount, relative)
	if err != nil {
		return nil, "", errors.Join(ErrUndoChanged, err)
	}
	if ids.mount != location.Mount || ids.parent != location.Parent {
		_ = parent.Close()
		return nil, "", ErrUndoChanged
	}
	return parent, filepath.Base(relative), nil
}

func (location operationLocation) absolutePath() string {
	return filepath.Join(location.Root.Path, filepath.FromSlash(location.Relative))
}

func (proof operationProof) valid() bool {
	return len(proof.Digest) == sha256.Size*2 && proof.Identity != ""
}

func proofForOperation(root *os.Root, name string, items []undoItem) (operationProof, error) {
	return buildOperationProof(items, func(item undoItem) (string, error) {
		return recoveryIdentity(root, filepath.Join(name, filepath.FromSlash(item.relative)), item.info)
	})
}

func buildOperationProof(items []undoItem, identify func(undoItem) (string, error)) (operationProof, error) {
	if len(items) == 0 {
		return operationProof{}, ErrUndoUnavailable
	}
	identity, err := identify(items[0])
	if err != nil {
		return operationProof{}, err
	}
	digest := sha256.New()
	_, _ = io.WriteString(digest, recoveryDigest(items))
	_, _ = io.WriteString(digest, "\x00"+identity)
	for _, item := range items[1:] {
		member, err := identify(item)
		if err != nil {
			return operationProof{}, err
		}
		_, _ = io.WriteString(digest, "\x00"+item.relative+"\x00"+member)
	}
	return operationProof{Identity: identity, Digest: hex.EncodeToString(digest.Sum(nil))}, nil
}

func (proof operationProof) matchesIdentity(root *os.Root, name string) bool {
	value, err := recoveryIdentity(root, name, nil)
	return err == nil && value == proof.Identity
}

func (proof operationProof) verify(ctx context.Context, root *os.Root, name string) error {
	_, err := proof.verifiedItems(ctx, root, name)
	return err
}

func (proof operationProof) verifiedItems(ctx context.Context, root *os.Root, name string) ([]undoItem, error) {
	if !proof.matchesIdentity(root, name) {
		return nil, ErrUndoChanged
	}
	items, err := captureUndoItems(ctx, root, name)
	if err != nil {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	// Capture has already rechecked every path against its FileInfo. Unix
	// exposes the same device and inode there as it does on an open handle.
	observed, err := buildOperationProof(items, func(item undoItem) (string, error) {
		if identity, ok := capturedFileIdentity(item.info); ok {
			return identity, nil
		}
		return recoveryIdentity(root, filepath.Join(name, filepath.FromSlash(item.relative)), item.info)
	})
	if err != nil || observed != proof {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return items, nil
}

// prepareOperation stores the identities of the intended publication before
// the caller's exclusive rename. Files the service cannot safely witness
// continue using the existing session-scoped behavior.
func (f *Files) prepareOperation(ctx context.Context, record undoRecord, resultRoot *os.Root,
	resultPath string) (operationRecord, error) {
	session := record.session
	hasSource := fileOperationHasSource(record.action) && !record.externalSource
	sourceSession := session
	if record.action == Move && record.sourceSession != nil {
		sourceSession = record.sourceSession
	}
	if session == nil || f.recoveryStateDir == "" || len(record.items) == 0 ||
		!undoRootAllowed(session, record.output.root) ||
		(hasSource && !undoRootAllowed(sourceSession, record.source.root)) {
		if record.publication != nil {
			return operationRecord{}, ErrUndoUnavailable
		}
		return operationRecord{}, nil
	}
	output, err := record.output.operationLocation()
	if err != nil {
		return operationRecord{}, errors.Join(ErrSourceRevision, err)
	}
	result, err := proofForOperation(resultRoot, resultPath, record.items)
	if err != nil {
		return operationRecord{}, errors.Join(ErrSourceRevision, err)
	}
	prepared := operationRecord{
		Version: 1, ID: UndoToken(operationPrefix + rand.Text()), Workspace: session.Workspace.ID,
		Action: record.action, Created: time.Now().UnixNano(), Output: output, Result: result,
		ExternalSource: record.externalSource,
	}
	if request := record.publication; request != nil {
		stage := filepath.Base(resultPath)
		if record.action == Copy {
			stage = filepath.ToSlash(filepath.Join(filepath.Base(filepath.Dir(resultPath)), stage))
		} else if record.action == Move {
			stage = ""
		}
		prepared.ID = request.id
		prepared.Publication = &publicationDraft{Intent: request.intent, Stage: stage}
	}
	if sourceSession != session {
		prepared.PeerWorkspace = sourceSession.Workspace.ID
	}
	if hasSource {
		source, err := record.source.operationLocation()
		if err != nil {
			return operationRecord{}, errors.Join(ErrSourceRevision, err)
		}
		prepared.Source = &source
	}
	workspace, err := f.openRecovery(session, true)
	if err != nil {
		return operationRecord{}, err
	}
	defer workspace.Close()
	if err := writeOperationRecord(ctx, workspace, prepared, false); err != nil {
		return operationRecord{}, err
	}
	return prepared, nil
}

func (f *Files) completeOperation(ctx context.Context, session *Session, prepared operationRecord,
	receipt Receipt) (Receipt, error) {
	ctx = context.WithoutCancel(ctx)
	receipt.UndoToken = prepared.ID
	receipt.OperationID = prepared.ID
	workspace, err := f.openRecovery(operationOwner(session), false)
	if err != nil {
		return receipt, err
	}
	defer workspace.Close()
	output, name, err := prepared.Output.open()
	if err != nil {
		return receipt, err
	}
	defer output.Close()
	if !prepared.Result.matchesIdentity(output, name) {
		return receipt, ErrUndoChanged
	}
	if err := syncRecoveryDirectory(output); err != nil {
		return receipt, err
	}
	if (prepared.Action == Move || prepared.Action == Rename) && prepared.Source != nil {
		source, _, err := prepared.Source.open()
		if err != nil {
			return receipt, err
		}
		syncErr := errors.Join(syncRecoveryDirectory(source), source.Close())
		if syncErr != nil {
			return receipt, syncErr
		}
	}
	prepared.Published = true
	return receipt, writeOperationRecord(ctx, workspace, prepared, true)
}

func (f *Files) publishOperation(ctx context.Context, source *os.Root, from string, destination *os.Root, to string,
	receipt Receipt, record undoRecord) (Receipt, error) {
	prepared, err := f.prepareOperation(ctx, record, source, from)
	if err != nil {
		return Receipt{}, err
	}
	if err := ctx.Err(); err != nil {
		f.dropUnpublished(record.session, prepared)
		return Receipt{}, err
	}
	if prepared.ID == "" {
		if err := checkPublicationGuard(ctx); err != nil {
			return Receipt{}, err
		}
		if err := moveUnoccupied(source, from, destination, to); err != nil {
			return Receipt{}, err
		}
		return f.saveUndo(receipt, record, destination), nil
	}
	if err := prepared.publish(ctx, record, source, from); err != nil {
		if prepared.Action == Move && prepared.PeerWorkspace == "" && errors.Is(err, errCrossVolume) {
			return f.publishCrossVolumeMove(ctx, record.session, prepared)
		}
		f.dropUnpublished(record.session, prepared)
		return Receipt{}, err
	}
	return f.completeOperation(ctx, record.session, prepared, receipt)
}

func (prepared operationRecord) publish(ctx context.Context, record undoRecord, source *os.Root, from string) error {
	target, out, err := prepared.Output.open()
	if err != nil {
		return err
	}
	defer target.Close()
	var parent *os.Root
	in := filepath.Base(from)
	if prepared.Action == Rename || prepared.Action == Move {
		parent, in, err = prepared.Source.open()
	} else {
		if prepared.Action == Copy {
			if err := record.verifyCopyOrigin(prepared.Source); err != nil {
				return err
			}
		}
		parent, err = source.OpenRoot(filepath.Dir(from))
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := checkedIdentity(parent, in, record.items[0].info, true); err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	if err := errors.Join(ctx.Err(), record.session.Context.Err()); err != nil {
		return err
	}
	if record.sourceSession != nil && record.sourceSession.Context.Err() != nil {
		return record.sourceSession.Context.Err()
	}
	if err := checkPublicationGuard(ctx); err != nil {
		return err
	}
	return moveUnoccupied(parent, in, target, out)
}

func (record undoRecord) verifyCopyOrigin(location *operationLocation) error {
	var source *os.Root
	var name string
	var err error
	if location != nil {
		source, name, err = location.open()
	} else {
		source, err = record.source.openParent()
		name = filepath.Base(filepath.FromSlash(record.source.relative))
	}
	if err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	defer source.Close()
	if err := checkedIdentity(source, name, record.original[0].info, true); err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	return nil
}

func (f *Files) dropUnpublished(session *Session, prepared operationRecord) {
	if prepared.ID == "" {
		return
	}
	workspace, err := f.openRecovery(operationOwner(session), false)
	if err != nil {
		return
	}
	defer workspace.Close()
	if err := workspace.Remove(string(prepared.ID) + ".json"); err == nil {
		_ = syncRecoveryDirectory(workspace)
	}
}

func operationOwner(session *Session) *Session {
	return &Session{Workspace: session.Workspace, Context: context.WithoutCancel(session.Context)}
}

func writeOperationRecord(ctx context.Context, workspace *os.Root, record operationRecord, replace bool) error {
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(body) > maxRecoveryRecord {
		return errors.New("the file operation receipt exceeds its storage budget")
	}
	if err := writeRootFileContext(ctx, workspace, string(record.ID)+".json", func(file *os.File) error {
		_, err := file.Write(body)
		return err
	}, replace); err != nil {
		return err
	}
	return syncRecoveryDirectory(workspace)
}

func readOperationRecord(workspace *os.Root, session *Session, token UndoToken, peers ...*Session) (operationRecord, error) {
	name := string(token) + ".json"
	info, err := workspace.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return operationRecord{}, ErrUndoUnavailable
	}
	if err != nil {
		return operationRecord{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRecoveryRecord {
		return operationRecord{}, ErrUndoChanged
	}
	file, err := workspace.Open(name)
	if err != nil {
		return operationRecord{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameSource(info, opened) {
		return operationRecord{}, ErrUndoChanged
	}
	var record operationRecord
	decoder := json.NewDecoder(io.LimitReader(file, maxRecoveryRecord+1))
	if err := decoder.Decode(&record); err != nil {
		return operationRecord{}, errors.Join(ErrUndoChanged, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || !record.valid(token) {
		return operationRecord{}, ErrUndoChanged
	}
	from, to := session, session
	if record.PeerWorkspace != "" {
		if len(peers) != 1 || peers[0] == nil || peers[0].Workspace.ID != record.PeerWorkspace {
			return operationRecord{}, ErrUndoUnavailable
		}
		if record.PeerOwnsOutput {
			to = peers[0]
		} else {
			from = peers[0]
		}
	}
	if record.Workspace != session.Workspace.ID || !undoRootAllowed(to, record.Output.Root) ||
		record.Source != nil && !undoRootAllowed(from, record.Source.Root) {
		return operationRecord{}, ErrUndoUnavailable
	}
	return record, nil
}

func (record operationRecord) valid(token UndoToken) bool {
	if record.Version != 1 || record.ID != token || !validOperationToken(token) || record.Created <= 0 ||
		!durableOperationAction(record.Action) ||
		(record.Undone != 0 && (!record.UndoStarted || record.Undone < record.Created)) ||
		(record.Stage == "") != (record.StageID == "") || (record.StageCleanup && record.Stage == "") {
		return false
	}
	if record.Action == Restore {
		if !record.Published || !validRecoveryToken(record.UndoOf) {
			return false
		}
	} else if record.UndoOf != "" && ((!validOperationToken(record.UndoOf) && !validRecoveryToken(record.UndoOf)) ||
		record.UndoOf == token || record.Action != Move && record.Action != Replace) {
		return false
	}
	if record.Edit != nil && (record.Action != Replace || record.UndoOf != "" || !record.Edit.valid()) {
		return false
	}
	if record.WriteRequest != nil && (record.Action != Write ||
		!record.WriteRequest.valid() || !record.Published && record.UndoStarted) {
		return false
	}
	if record.Publication != nil && !record.Publication.valid(record.Action) {
		return false
	}
	if record.PeerWorkspace != "" && (record.Action != Move || record.PeerWorkspace == record.Workspace ||
		record.CrossMove != nil || record.Source == nil) || record.PeerOwnsOutput && record.PeerWorkspace == "" {
		return false
	}
	if record.CrossMove != nil && (record.Action != Move || record.Source == nil ||
		*record.Source == record.Output ||
		record.UndoOf != "" && !validOperationToken(record.UndoOf) ||
		!record.CrossMove.valid() || !record.Published && (record.CrossMove.Cleaned || record.UndoStarted)) {
		return false
	}
	if record.InverseID != "" {
		validInverse := validRecoveryToken(record.InverseID)
		if record.reversesByMove() || record.Action == Replace {
			validInverse = validOperationToken(record.InverseID)
		}
		if !record.UndoStarted || !validInverse || record.InverseID == token || record.Stage != "" {
			return false
		}
	}
	if record.Stage != "" {
		suffix, ok := strings.CutPrefix(record.Stage, ".gasset-undo-")
		if !record.UndoStarted || !ok || !validOperationToken(UndoToken(operationPrefix+suffix)) ||
			(record.Action != Copy && record.Action != NewFolder) {
			return false
		}
	}
	if record.ExternalSource && record.Action != Copy {
		return false
	}
	hasSource := fileOperationHasSource(record.Action) && !record.ExternalSource
	if (record.Source != nil) != hasSource {
		return false
	}
	if record.Action == Replace {
		if !record.validReplaceUndo() {
			return false
		}
	} else if record.Replace != nil {
		return false
	}
	return record.Output.valid() && record.Result.valid() && (record.Source == nil || record.Source.valid())
}

func (record operationRecord) validReplaceUndo() bool {
	undo := record.Replace
	if undo == nil || len(undo.PreviousDigest) != sha256.Size*2 {
		return false
	}
	if _, err := hex.DecodeString(undo.PreviousDigest); err != nil {
		return false
	}
	if record.InverseID == "" {
		return undo.Stage == "" && undo.StageIdentity == ""
	}
	suffix, ok := strings.CutPrefix(undo.Stage, ".gasset-replace-")
	return ok && validOperationToken(UndoToken(operationPrefix+suffix)) && undo.StageIdentity != ""
}

// walkOperationHistory expects the file service write lock from its caller.
func (f *Files) walkOperationHistory(ctx context.Context, session *Session, visit func(operationHistoryRow) error) error {
	workspace, err := f.openRecovery(session, false)
	if errors.Is(err, ErrUndoUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	defer workspace.Close()
	dir, err := workspace.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(64)
		for _, entry := range entries {
			name, ok := strings.CutSuffix(entry.Name(), ".json")
			token := UndoToken(name)
			if !ok || entry.IsDir() || !validOperationToken(token) {
				continue
			}
			record, err := readOperationRecord(workspace, session, token)
			if errors.Is(err, ErrUndoUnavailable) {
				continue
			}
			if err != nil {
				return err
			}
			row, err := f.operationRow(workspace, session, record)
			if errors.Is(err, ErrUndoUnavailable) {
				continue
			}
			if err != nil {
				return err
			}
			if err := visit(row); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (f *Files) operationRow(workspace *os.Root, session *Session, record operationRecord) (operationHistoryRow, error) {
	if record.awaitingPublication() {
		return operationHistoryRow{}, ErrUndoUnavailable
	}
	if record.CrossMove != nil && record.UndoOf != "" {
		if _, err := record.readCrossMoveParent(workspace, session); err != nil {
			if errors.Is(err, ErrUndoChanged) {
				return operationHistoryRow{}, ErrUndoUnavailable
			}
			return operationHistoryRow{}, err
		}
	}
	undoneAt, err := f.completedInverse(workspace, session, record)
	if err != nil {
		return operationHistoryRow{}, err
	}
	undoPublished := undoneAt != 0 || record.undoPublished()
	resultPresent := !undoPublished && record.resultPresent(record.Output)
	publicationPending := record.CrossMove != nil && !record.Published
	if !record.Published && !resultPresent && !undoPublished && !publicationPending {
		return operationHistoryRow{}, ErrUndoUnavailable
	}
	pending := record.InverseID != "" && undoneAt == 0
	row := operationHistoryRow{
		ID: record.ID, Action: record.Action, CreatedAt: record.Created, UndoneAt: undoneAt,
		OutputRootID: record.Output.Root.ID, OutputPath: record.Output.Relative,
		UndoAvailable: !publicationPending && (resultPresent || pending), UndoPublished: undoPublished,
		UndoPending: pending, UndoOf: record.UndoOf, PublicationPending: publicationPending,
		CleanupPending: record.CrossMove != nil && record.Published && !record.CrossMove.Cleaned,
	}
	if undoneAt != 0 {
		row.InverseID = record.InverseID
	}
	if record.Source != nil {
		row.SourceRootID, row.SourcePath = record.Source.Root.ID, record.Source.Relative
	}
	return row, nil
}

func (record operationRecord) awaitingPublication() bool {
	return !record.Published && (record.WriteRequest != nil || record.Publication != nil ||
		record.Action == Replace && (record.Edit != nil || record.UndoOf != ""))
}

func (f *Files) completedInverse(workspace *os.Root, session *Session, record operationRecord) (int64, error) {
	if record.Undone != 0 || record.InverseID == "" {
		return record.Undone, nil
	}
	if record.reversesByMove() {
		return record.readMoveInverse(workspace, session)
	}
	if record.Action == Replace {
		return record.readReplaceInverse(workspace, session)
	}
	retained, err := f.readRetainedOperation(session, record.ID, record.InverseID, record.Output)
	if errors.Is(err, ErrUndoUnavailable) {
		return 0, nil
	}
	if err == nil && retained.retainedOutputProof() != record.Result {
		return 0, ErrUndoChanged
	}
	return retained.RetainedAt, err
}

func (record operationRecord) resultPresent(location operationLocation) bool {
	parent, name, err := location.open()
	if err != nil {
		return false
	}
	defer parent.Close()
	return record.Result.matchesIdentity(parent, name)
}

func (record operationRecord) undoPublished() bool {
	if !record.UndoStarted {
		return false
	}
	if record.reversesByMove() {
		if record.CrossMove != nil {
			return false
		}
		return record.Source != nil && record.resultPresent(*record.Source) && !record.resultPresent(record.Output)
	}
	if record.StageCleanup {
		return true
	}
	if record.Stage == "" {
		return false
	}
	output, _, err := record.Output.open()
	if err != nil {
		return false
	}
	defer output.Close()
	stage, err := openRecoveryStage(output, record.Stage, record.StageID)
	if err != nil {
		return false
	}
	defer stage.Close()
	return record.Result.matchesIdentity(stage, recoveryAsset)
}
