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

const fileWriteStagePrefix = ".gasset-write-"

type fileWriteData struct {
	Input string `json:"input_digest"`
	Stage string `json:"stage"`
}

func (data fileWriteData) valid() bool {
	suffix, ok := strings.CutPrefix(data.Stage, fileWriteStagePrefix)
	if !ok || !validOperationToken(UndoToken(operationPrefix+suffix)) || len(data.Input) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(data.Input)
	return err == nil
}

func writeInputDigest(request FileRequest, directory string) string {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%q\x00%q\x00%q\x00%q\x00%t\x00%x",
		request.DestinationRoot.ID, request.DestinationRoot.Path, filepath.ToSlash(directory),
		request.Name, request.KeepBoth, sha256.Sum256(request.Contents))
	return hex.EncodeToString(digest.Sum(nil))
}

type textWriteAdmission struct {
	purpose    string
	authorize  func() error
	replayOnly bool
}

var errTextWriteUnprepared = errors.New("the validated write has no reservation")

// WriteValidatedText uses the regular write journal for content that must be
// validated before creation. The validation purpose participates in replay
// identity. Validation runs outside the file lock and is skipped for a durable
// reservation. Missing folders are created after validation. Authorization is
// checked again before creating a missing folder or publishing the file.
func (f *Files) WriteValidatedText(ctx context.Context, request FileRequest, purpose string,
	authorize func() error, validate func(context.Context) error) (Receipt, error) {
	if request.Action != Write || request.Session == nil || request.RequestKey == "" ||
		purpose == "" || authorize == nil || validate == nil {
		return Receipt{}, errors.New("invalid validated file write")
	}
	end, err := request.Session.BeginWork()
	if err != nil {
		return Receipt{}, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(request.Session.Context, cancel)
	defer stop()
	write := func(replayOnly bool) (Receipt, error) {
		f.write.Lock()
		defer f.write.Unlock()
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		if !undoRootAllowed(request.Session, request.DestinationRoot) {
			return Receipt{}, errors.New("destination root is outside the active workspace")
		}
		if err := authorize(); err != nil {
			return Receipt{}, err
		}
		return f.writeNewText(ctx, request, textWriteAdmission{purpose, authorize, replayOnly})
	}
	if receipt, err := write(true); !errors.Is(err, errTextWriteUnprepared) {
		return receipt, err
	}
	if err := validate(ctx); err != nil {
		return Receipt{}, err
	}
	return write(false)
}

func (f *Files) writeNewText(ctx context.Context, request FileRequest, admission textWriteAdmission) (Receipt, error) {
	if !validReplaceBody(request.Contents) {
		return Receipt{}, errors.New("file contents must be UTF-8 text within the source edit budget")
	}
	if len(request.RequestKey) > 128 {
		return Receipt{}, errors.New("a write request key must be at most 128 bytes")
	}
	directory := filepath.FromSlash(request.Directory)
	if directory == "" {
		directory = "."
	}
	if !filepath.IsLocal(directory) || !ValidName(request.Name) ||
		!ValidTransferPath(filepath.ToSlash(filepath.Join(directory, request.Name))) {
		return Receipt{}, errors.New("enter a valid destination folder and file name")
	}
	directory = filepath.Clean(directory)
	if err := CheckInstallationWrite(filepath.Join(request.DestinationRoot.Path, directory, request.Name)); err != nil {
		return Receipt{}, err
	}
	var workspace *os.Root
	var id UndoToken
	var input string
	if request.RequestKey != "" {
		var err error
		workspace, err = f.openRecovery(request.Session, true)
		if err != nil {
			return Receipt{}, err
		}
		defer workspace.Close()
		id = keyedOperationID("file-write-v1", request.Session.Workspace.ID, request.RequestKey)
		input = writeInputDigest(request, directory)
		if admission.purpose != "" {
			sum := sha256.Sum256(fmt.Appendf(nil, "validated-write-v1\x00%q\x00%s", admission.purpose, input))
			input = hex.EncodeToString(sum[:])
		}
		record, err := readOperationRecord(workspace, request.Session, id)
		if err == nil {
			return f.resumeTextWrite(ctx, request.Session, workspace, record, input, admission.authorize)
		}
		if !errors.Is(err, ErrUndoUnavailable) {
			return Receipt{}, err
		}
		if _, err := workspace.Lstat(string(id) + ".json"); !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, ErrUndoUnavailable
		}
		if admission.replayOnly {
			return Receipt{}, errTextWriteUnprepared
		}
	}
	destination, err := openPhysicalMount(request.DestinationRoot)
	if err != nil {
		return Receipt{}, err
	}
	defer destination.Close()
	if err := prepareTextWriteDirectory(ctx, destination, directory, admission.authorize); err != nil {
		return Receipt{}, err
	}
	to, err := availableName(destination, directory, request.Name, request.KeepBoth)
	if err != nil {
		return Receipt{}, err
	}
	if workspace == nil {
		receipt := Receipt{Action: Write, Path: filepath.Join(request.DestinationRoot.Path, to)}
		output, _ := captureUndoLocation(request.DestinationRoot, destination, to)
		stage, items, clean, err := stageTextWrite(ctx, destination, directory, request.Contents)
		if err != nil {
			return Receipt{}, err
		}
		defer clean()
		record := undoRecord{session: request.Session, action: Write, output: output, items: items}
		return f.publishOperation(ctx, destination, stage, destination, to, receipt, record)
	}
	record, err := prepareKeyedTextWrite(ctx, request, workspace, destination, to, id, input)
	if err != nil {
		return Receipt{}, err
	}
	return f.resumeTextWrite(ctx, request.Session, workspace, record, input, admission.authorize)
}

func prepareTextWriteDirectory(ctx context.Context, mount *os.Root, directory string, authorize func() error) error {
	if authorize == nil || directory == "." {
		return verifyScanDirectory(mount, filepath.ToSlash(directory))
	}
	parent := mount
	defer func() {
		if parent != mount {
			_ = parent.Close()
		}
	}()
	for component := range strings.SplitSeq(filepath.ToSlash(directory), "/") {
		child, _, err := openRecoveryDirectory(parent, component)
		if errors.Is(err, fs.ErrNotExist) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := authorize(); err != nil {
				return err
			}
			if err := parent.Mkdir(component, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			if err := syncRecoveryDirectory(parent); err != nil {
				return err
			}
			child, _, err = openRecoveryDirectory(parent, component)
		}
		if err != nil {
			return err
		}
		if parent != mount {
			_ = parent.Close()
		}
		parent = child
	}
	return nil
}

func stageTextWrite(ctx context.Context, destination *os.Root, directory string, body []byte) (
	string, []undoItem, func(), error) {
	stage := filepath.Join(directory, fileWriteStagePrefix+rand.Text())
	file, err := destination.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return "", nil, nil, err
	}
	created, err := file.Stat()
	if err != nil {
		return "", nil, nil, errors.Join(err, file.Close())
	}
	clean := func() {
		if checkedIdentity(destination, stage, created, false) == nil {
			_ = destination.Remove(stage)
		}
	}
	if err := writeRegularFile(ctx, bytes.NewReader(body), file, int64(len(body)), nil, nil); err != nil {
		clean()
		return "", nil, nil, err
	}
	items, err := captureUndoItems(ctx, destination, stage)
	if err == nil && (len(items) != 1 || items[0].digest != sha256.Sum256(body) ||
		checkedIdentity(destination, stage, created, false) != nil) {
		err = ErrSourceRevision
	}
	if err != nil {
		clean()
		return "", nil, nil, err
	}
	return stage, items, clean, nil
}

func prepareKeyedTextWrite(ctx context.Context, request FileRequest, workspace, mount *os.Root,
	to string, id UndoToken, input string) (operationRecord, error) {
	parent, identity, err := recoveryParent(mount, to)
	if err != nil {
		return operationRecord{}, err
	}
	defer parent.Close()
	stage, items, clean, err := stageTextWrite(ctx, parent, ".", request.Contents)
	if err != nil {
		return operationRecord{}, err
	}
	result, err := proofForOperation(parent, stage, items)
	if err == nil {
		err = errors.Join(syncRecoveryDirectory(parent), ctx.Err(), request.Session.Context.Err())
	}
	if err != nil {
		clean()
		return operationRecord{}, err
	}
	record := operationRecord{
		Version: 1, ID: id, Workspace: request.Session.Workspace.ID, Action: Write, Created: time.Now().UnixNano(),
		Output: operationLocation{Root: request.DestinationRoot, Relative: filepath.ToSlash(to),
			Mount: identity.mount, Parent: identity.parent},
		Result: result, WriteRequest: &fileWriteData{Input: input, Stage: stage},
	}
	if !record.valid(id) {
		clean()
		return operationRecord{}, ErrUndoUnavailable
	}
	if err := writeOperationRecord(ctx, workspace, record, false); err != nil {
		// Any other error may have arrived after the manifest was published.
		if errors.Is(err, fs.ErrExist) {
			clean()
			return readOperationRecord(workspace, request.Session, id)
		}
		return operationRecord{}, err
	}
	return record, nil
}

func (f *Files) resumeTextWrite(ctx context.Context, session *Session, workspace *os.Root,
	record operationRecord, input string, authorize func() error) (Receipt, error) {
	if record.Action != Write || record.WriteRequest == nil || record.WriteRequest.Input != input {
		return Receipt{}, errors.Join(ErrConflict, errors.New("the write request key was used with different input"))
	}
	receipt := Receipt{Action: Write, Path: record.Output.absolutePath(), OperationID: record.ID, UndoToken: record.ID}
	if record.Published {
		return receipt, nil
	}
	// A previous manifest write may have stopped after linking its name.
	// Make the reservation durable before it can create the final file.
	if err := syncRecoveryDirectory(workspace); err != nil {
		return Receipt{}, err
	}
	target, name, err := record.Output.open()
	if err != nil {
		return Receipt{}, err
	}
	defer target.Close()
	if _, err := target.Lstat(name); err == nil {
		if !record.Result.matchesIdentity(target, name) {
			return Receipt{}, ErrConflict
		}
	} else {
		if !errors.Is(err, fs.ErrNotExist) {
			return Receipt{}, err
		}
		stage := record.WriteRequest.Stage
		items, err := record.Result.verifiedItems(ctx, target, stage)
		if err != nil {
			return Receipt{}, err
		}
		if err := errors.Join(ctx.Err(), session.Context.Err(), checkedIdentity(target, stage, items[0].info, true)); err != nil {
			return Receipt{}, err
		}
		if authorize != nil {
			if err := authorize(); err != nil {
				return Receipt{}, err
			}
		}
		if err := moveUnoccupied(target, stage, target, name); err != nil {
			return Receipt{}, err
		}
	}
	ctx = context.WithoutCancel(ctx)
	if err := record.Result.verify(ctx, target, name); err != nil {
		return receipt, err
	}
	return f.completeOperation(ctx, session, record, receipt)
}
