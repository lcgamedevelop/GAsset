package library

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Action string

const (
	NewFolder Action = "new-folder"
	Rename    Action = "rename"
	Delete    Action = "delete"
	Trash     Action = "trash"
	Copy      Action = "copy"
	Move      Action = "move"
	Write     Action = "write"
	Replace   Action = "replace"
	Restore   Action = "restore"
	Undo      Action = "undo"
)

var ErrConflict = errors.New("the destination already contains that name")
var errCrossVolume = errors.New("moving requires both locations on the same volume")

type FileRequest struct {
	Action                 Action
	Session                *Session
	SourceRoot             Root
	Source                 Entry
	SourceSelection        ImportSource
	DestinationRoot        Root
	Directory              string
	DirectoryIdentity      string
	Name                   string
	KeepBoth               bool
	Contents               []byte
	RequestKey             string
	ExpectedSHA256         string
	expectedSelectionProof string
	beforeRetirement       func() error
}

type Receipt struct {
	Action             Action    `json:"action"`
	Path               string    `json:"path"`
	UndoToken          UndoToken `json:"undo_token,omitempty"`
	OperationID        UndoToken `json:"operation_id,omitempty"`
	DirectoryIdentity  string    `json:"directory_identity,omitempty"`
	PublicationPending bool      `json:"publication_pending,omitempty"`
	CleanupPending     bool      `json:"cleanup_pending,omitempty"`
}

type Files struct {
	write            sync.Mutex
	undo             map[UndoToken]undoRecord
	undoOrder        []UndoToken
	recoveryStateDir string
}

// NewFiles creates the shared file service with an application recovery area.
func NewFiles(stateDir string) *Files {
	return &Files{recoveryStateDir: stateDir}
}

// WithSourceWrite coordinates mounted source changes with other workspace writes.
func (f *Files) WithSourceWrite(ctx context.Context, write func() error) error {
	f.write.Lock()
	defer f.write.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return write()
}

func (f *Files) Execute(ctx context.Context, request FileRequest) (Receipt, error) {
	name := request.Source.Name
	if name == "" {
		name = request.Name
	}
	ctx, task, finish := startFileTask(ctx, request.Session, string(request.Action), name)
	defer finish()
	f.write.Lock()
	defer f.write.Unlock()
	task.Update("applying", 0, 0)
	return f.executeLocked(ctx, request)
}

func (f *Files) executeLocked(ctx context.Context, request FileRequest) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	var source *os.Root
	createsEntry := request.Action == NewFolder || request.Action == Write
	if !createsEntry && !undoRootAllowed(request.Session, request.SourceRoot) {
		return Receipt{}, errors.New("source root is outside the active workspace")
	}
	if !createsEntry && request.Action != Copy {
		if err := CheckInstallationWrite(filepath.Join(request.SourceRoot.Path, filepath.FromSlash(request.Source.Relative))); err != nil {
			return Receipt{}, err
		}
	}
	if createsEntry || request.Action == Copy || request.Action == Move {
		if !undoRootAllowed(request.Session, request.DestinationRoot) {
			return Receipt{}, errors.New("destination root is outside the active workspace")
		}
	}
	if !createsEntry {
		root, err := openPhysicalMount(request.SourceRoot)
		if err != nil {
			return Receipt{}, err
		}
		source = root
		defer source.Close()
		if err := verifySource(source, request.Source); err != nil {
			if request.Action == Delete || request.Action == Trash {
				return Receipt{}, errors.Join(ErrSourceRevision, err)
			}
			return Receipt{}, err
		}
		if request.ExpectedSHA256 != "" {
			if request.Action != Delete || request.Session == nil || request.Source.Directory {
				return Receipt{}, errors.New("a source digest requires a regular file deletion")
			}
			captured, err := request.Session.CaptureIndexedImportSource(ctx, request.Source)
			if err != nil {
				return Receipt{}, errors.Join(ErrSourceRevision, err)
			}
			content, err := captured.FingerprintTransfer(ctx, nil)
			if err != nil || content.SHA256 != request.ExpectedSHA256 {
				return Receipt{}, errors.Join(ErrSourceRevision, err)
			}
			request.SourceSelection = captured
		}
	}
	from := filepath.FromSlash(request.Source.Relative)
	switch request.Action {
	case Delete, Trash:
		return f.deleteRecoverable(ctx, source, request)
	case Rename:
		if !ValidName(request.Name) {
			return Receipt{}, errors.New("enter a valid file name")
		}
		to := filepath.Join(filepath.Dir(from), request.Name)
		if err := CheckInstallationWrite(filepath.Join(request.SourceRoot.Path, to)); err != nil {
			return Receipt{}, err
		}
		if from == to {
			return Receipt{Action: Rename, Path: filepath.Join(request.SourceRoot.Path, from)}, nil
		}
		origin, items := watchUndo(ctx, request.SourceRoot, source, from)
		output, _ := captureUndoLocation(request.SourceRoot, source, to)
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		if err := verifySource(source, request.Source); err != nil {
			return Receipt{}, err
		}
		if len(items) > 0 && checkedIdentity(source, from, items[0].info, true) != nil {
			return Receipt{}, ErrSourceRevision
		}
		receipt := Receipt{Action: Rename, Path: filepath.Join(request.SourceRoot.Path, to)}
		record := undoRecord{session: request.Session, action: Rename, output: output, source: origin, items: items}
		return f.publishOperation(ctx, source, from, source, to, receipt, record)
	case Write:
		return f.writeNewText(ctx, request, textWriteAdmission{})
	case NewFolder, Copy, Move:
		return f.writeTo(ctx, source, request)
	default:
		return Receipt{}, errors.New("unsupported file action")
	}
}

func (f *Files) writeTo(ctx context.Context, source *os.Root, request FileRequest) (Receipt, error) {
	destination, err := openPhysicalMount(request.DestinationRoot)
	if err != nil {
		return Receipt{}, err
	}
	defer destination.Close()
	directory := filepath.FromSlash(request.Directory)
	if directory == "" {
		directory = "."
	}
	if !filepath.IsLocal(directory) {
		return Receipt{}, errors.New("destination folder is outside the mount")
	}
	if err := verifyScanDirectory(destination, filepath.ToSlash(directory)); err != nil {
		return Receipt{}, err
	}
	if request.DirectoryIdentity != "" {
		identity, err := recoveryIdentity(destination, directory, nil)
		if err != nil || identity != request.DirectoryIdentity {
			return Receipt{}, ErrSourceRevision
		}
	}
	name := request.Name
	if name == "" && fileOperationHasSource(request.Action) {
		name = request.Source.Name
	}
	if !ValidName(name) {
		return Receipt{}, errors.New("enter a valid destination name")
	}
	var publication *publicationRequest
	if request.Action == NewFolder && request.RequestKey != "" {
		publication = newPublicationRequest(request.Session, request.RequestKey, request.Action, request.DestinationRoot,
			filepath.ToSlash(directory), name, request.KeepBoth, request.DirectoryIdentity)
		if receipt, found, err := f.resumePublication(ctx, request.Session, publication); found || err != nil {
			return receipt, err
		}
	}
	to, err := availableName(destination, directory, name, request.KeepBoth)
	if err != nil {
		return Receipt{}, err
	}
	if err := CheckInstallationWrite(filepath.Join(request.DestinationRoot.Path, to)); err != nil {
		return Receipt{}, err
	}
	receipt := Receipt{Action: request.Action, Path: filepath.Join(request.DestinationRoot.Path, to)}
	output, _ := captureUndoLocation(request.DestinationRoot, destination, to)
	if request.Action == NewFolder {
		stage := filepath.Join(directory, ".gasset-"+rand.Text())
		if err := destination.Mkdir(stage, 0o755); err != nil {
			return Receipt{}, err
		}
		defer destination.Remove(stage)
		if request.DirectoryIdentity != "" {
			if output.parent == nil {
				return Receipt{}, ErrSourceRevision
			}
			current, err := recoveryIdentity(destination, directory, output.parent)
			if err != nil || current != request.DirectoryIdentity {
				return Receipt{}, ErrSourceRevision
			}
			receipt.DirectoryIdentity, err = recoveryIdentity(destination, stage, nil)
			if err != nil {
				return Receipt{}, err
			}
		}
		items, _ := captureUndoItems(ctx, destination, stage)
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		record := undoRecord{session: request.Session, action: NewFolder, output: output, items: items, publication: publication}
		return f.publishOperation(ctx, destination, stage, destination, to, receipt, record)
	}
	from := filepath.FromSlash(request.Source.Relative)
	if request.Source.Directory {
		sourcePath, sourceErr := request.SourceRoot.Resolve(request.Source.Relative)
		targetDir, targetErr := request.DestinationRoot.Resolve(request.Directory)
		if err := errors.Join(sourceErr, targetErr); err != nil {
			return Receipt{}, err
		}
		if relative, err := filepath.Rel(sourcePath, targetDir); err == nil && filepath.IsLocal(relative) {
			return Receipt{}, errors.New("a folder cannot be copied or moved into itself")
		}
	}
	origin, original := watchUndo(ctx, request.SourceRoot, source, from)
	record := undoRecord{session: request.Session, action: request.Action, output: output, source: origin}
	if request.Action == Move {
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		if err := verifySource(source, request.Source); err != nil {
			return Receipt{}, err
		}
		if len(original) > 0 && checkedIdentity(source, from, original[0].info, true) != nil {
			return Receipt{}, ErrSourceRevision
		}
		record.items = original
		return f.publishOperation(ctx, source, from, destination, to, receipt, record)
	}
	record.original = original
	verify := func() error { return verifySource(source, request.Source) }
	var result Receipt
	err = publishCopy(ctx, source, from, destination, to, request.Source.Directory, func(stage string) error {
		record.items = captureUndoCopy(ctx, destination, stage, original)
		if err := verify(); err != nil {
			return err
		}
		var err error
		result, err = f.publishOperation(ctx, destination, stage, destination, to, receipt, record)
		return err
	})
	return result, err
}

func publishCopy(ctx context.Context, source *os.Root, from string, destination *os.Root, to string,
	directory bool, publish func(string) error) (err error) {
	stage := filepath.Join(filepath.Dir(to), ".gasset-"+rand.Text())
	if err := destination.Mkdir(stage, 0o700); err != nil {
		return err
	}
	stageInfo, err := destination.Lstat(stage)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, removeCopyStage(destination, stage, stageInfo))
	}()
	stagedEntry := filepath.Join(stage, "asset")
	if err := transfer(ctx, source, from, destination, stagedEntry, directory); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publish(stagedEntry)
}

func moveUnoccupied(source *os.Root, from string, destination *os.Root, to string) error {
	sourceDir, err := source.Open(filepath.Dir(from))
	if err != nil {
		return err
	}
	defer sourceDir.Close()
	destinationDir, err := destination.Open(filepath.Dir(to))
	if err != nil {
		return err
	}
	defer destinationDir.Close()
	err = renameUnoccupied(sourceDir, filepath.Base(from), destinationDir, filepath.Base(to))
	if errors.Is(err, fs.ErrExist) {
		return ErrConflict
	}
	return err
}

func verifySource(root *os.Root, entry Entry) error {
	relative := filepath.FromSlash(entry.Relative)
	if entry.Symlink || !filepath.IsLocal(relative) {
		return errors.New("source is not a mounted asset")
	}
	if err := verifyScanDirectory(root, filepath.ToSlash(filepath.Dir(relative))); err != nil {
		return err
	}
	info, err := root.Lstat(relative)
	if err != nil {
		return err
	}
	if (!info.Mode().IsRegular() && !info.IsDir()) || info.IsDir() != entry.Directory ||
		info.ModTime().UnixNano() != entry.Modified || !entry.Directory && info.Size() != entry.Size {
		return errors.New("source changed; refresh the library")
	}
	return nil
}

func availableName(root *os.Root, directory, name string, keepBoth bool) (string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for number := 1; ; number++ {
		candidate := name
		if number > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", base, number, ext)
		}
		path := filepath.Join(directory, candidate)
		_, err := root.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		if !keepBoth {
			return "", ErrConflict
		}
	}
}

func transfer(ctx context.Context, source *os.Root, from string, destination *os.Root, to string, directory bool) error {
	if !directory {
		info, err := source.Lstat(from)
		if err != nil {
			return err
		}
		return copyFile(ctx, source, from, destination, to, info, nil)
	}
	tree, err := source.OpenRoot(from)
	if err != nil {
		return err
	}
	defer tree.Close()

	type file struct {
		source, destination string
		info                fs.FileInfo
	}
	batch := make([]file, 0, copyBatchSize)
	flush := func() error {
		err := copyFileBatch(ctx, batch, func(ctx context.Context, item file, syncFile stagedFileSync) error {
			return copyFile(ctx, tree, item.source, destination, item.destination, item.info, syncFile)
		})
		batch = batch[:0]
		return err
	}
	if err := fs.WalkDir(tree.FS(), ".", func(relative string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.FromSlash(relative)
		target := filepath.Join(to, path)
		if entry.IsDir() {
			return destination.Mkdir(target, 0o750)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("cannot copy %s", relative)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		batch = append(batch, file{source: path, destination: target, info: info})
		if len(batch) == cap(batch) {
			return flush()
		}
		return nil
	}); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	return copyDirectoryAttributes(ctx, tree, ".", destination, to)
}

func copyFile(ctx context.Context, source *os.Root, from string, destination *os.Root, to string,
	observed fs.FileInfo, syncFile stagedFileSync) error {
	if !observed.Mode().IsRegular() {
		return ErrSourceRevision
	}
	if err := checkedIdentity(source, from, observed, true); err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	input, err := source.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !sameSource(observed, info) || info.Mode() != observed.Mode() {
		return errors.Join(ErrSourceRevision, err)
	}
	return copyRegularFile(ctx, input, destination, to, 0o600, info.Size(), func(output *os.File) error {
		if err := checkedIdentity(source, from, info, true); err != nil {
			return errors.Join(ErrSourceRevision, err)
		}
		return setCopyFileAttributes(destination, to, output, info)
	}, syncFile)
}

func copyDirectoryAttributes(ctx context.Context, source *os.Root, from string, destination *os.Root, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := source.Lstat(from)
	if err != nil || !info.IsDir() {
		return errors.Join(ErrSourceRevision, err)
	}
	entries, err := fs.ReadDir(destination.FS(), filepath.ToSlash(to))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			name := entry.Name()
			if err := copyDirectoryAttributes(ctx, source, filepath.Join(from, name),
				destination, filepath.Join(to, name)); err != nil {
				return err
			}
		}
	}
	if err := checkedIdentity(source, from, info, true); err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	return setCopyDirectoryAttributes(destination, to, info)
}

func removeCopyStage(destination *os.Root, path string, expected fs.FileInfo) error {
	if _, err := destination.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := checkedIdentity(destination, path, expected, false); err != nil {
		return err
	}
	if err := destination.RemoveAll(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrPermission) {
		return err
	}

	// Preserved directory permissions may make the private staged tree
	// read-only. Restore owner access before removing any remainder.
	stage, info, err := openRecoveryDirectory(destination, path)
	if err != nil {
		return err
	}
	defer stage.Close()
	if !os.SameFile(expected, info) {
		return ErrUndoChanged
	}
	err = fs.WalkDir(stage.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return changeCopyDirectoryMode(stage, filepath.FromSlash(name), info, info.Mode().Perm()|0o700)
	})
	if err != nil {
		return err
	}
	if err := checkedIdentity(destination, path, expected, false); err != nil {
		return err
	}
	return destination.RemoveAll(path)
}

func copyRegularFile(ctx context.Context, input *os.File, destination *os.Root, name string,
	mode fs.FileMode, size int64, setMetadata func(*os.File) error, syncFile stagedFileSync) error {
	output, err := destination.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	return writeRegularFile(ctx, input, output, size, setMetadata, syncFile)
}

func writeRegularFile(ctx context.Context, input io.Reader, output *os.File, size int64,
	setMetadata func(*os.File) error, syncFile stagedFileSync) error {
	var source io.Reader = cancelReader{ctx: ctx, source: input}
	if size >= 0 {
		source = io.LimitReader(source, size+1)
	}
	written, err := io.Copy(output, source)
	if err == nil && size >= 0 && written != size {
		err = ErrSourceRevision
	}
	if err == nil && setMetadata != nil {
		err = setMetadata(output)
	}
	if err == nil {
		if syncFile == nil {
			syncFile = (*os.File).Sync
		}
		err = syncFile(output)
	}
	return errors.Join(err, output.Close())
}

type cancelReader struct {
	ctx    context.Context
	source io.Reader
}

func (r cancelReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(buffer)
}
