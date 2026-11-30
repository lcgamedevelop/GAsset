package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// UndoToken identifies one reversible operation issued by this Files service.
type UndoToken string

var (
	ErrUndoUnavailable = errors.New("the file undo is unavailable")
	ErrUndoChanged     = errors.New("files changed after the operation and cannot be undone")
)

const maxUndoReceipts = 64

type undoLocation struct {
	root     Root
	relative string
	physical string
	mount    fs.FileInfo
	parent   fs.FileInfo
}

type undoItem struct {
	relative string
	info     fs.FileInfo
	digest   [sha256.Size]byte
}

type undoFileHasher struct {
	buffer []byte
	hash   hash.Hash
}

func (hasher *undoFileHasher) read(ctx context.Context, root *os.Root, name string, expected fs.FileInfo,
	volume string) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if err := ctx.Err(); err != nil {
		return digest, err
	}
	file, err := root.Open(name)
	if err != nil {
		return digest, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameUndoObservation(expected, opened) {
		return digest, errors.Join(ErrUndoChanged, err)
	}
	if volume != "" {
		if current, err := recoveryMountIdentity(file); err != nil || current != volume {
			return digest, errors.Join(ErrUndoChanged, err)
		}
	}
	size := expected.Size()
	if needed := int(min(size+1, 32*1024)); needed > len(hasher.buffer) {
		hasher.buffer = make([]byte, needed)
	}
	if hasher.hash == nil {
		hasher.hash = sha256.New()
	}
	hasher.hash.Reset()
	n, err := io.CopyBuffer(hasher.hash, io.LimitReader(cancelReader{ctx, file}, size+1), hasher.buffer)
	if err != nil || n != size {
		return digest, errors.Join(ErrUndoChanged, err)
	}
	_ = hasher.hash.Sum(digest[:0])
	return digest, nil
}

func sameUndoObservation(expected, observed fs.FileInfo) bool {
	// Directory enumeration and stat can report different allocation sizes for the same object.
	return os.SameFile(expected, observed) && expected.Mode() == observed.Mode() &&
		expected.ModTime().Equal(observed.ModTime()) && (expected.IsDir() || expected.Size() == observed.Size())
}

func checkUndoObservation(root *os.Root, name string, expected fs.FileInfo) error {
	observed, err := root.Lstat(name)
	if err != nil || !sameUndoObservation(expected, observed) {
		return errors.Join(ErrUndoChanged, err)
	}
	return nil
}

type undoRecord struct {
	session        *Session
	action         Action
	output         undoLocation
	source         undoLocation
	items          []undoItem
	original       []undoItem
	externalSource bool
	sourceSession  *Session
	publication    *publicationRequest
}

func undoRootAllowed(session *Session, root Root) bool {
	if session == nil {
		return true
	}
	if session.Context.Err() != nil {
		return false
	}
	for _, mounted := range session.Workspace.Roots {
		if mounted.ID == root.ID && mounted.Path == root.Path {
			return true
		}
	}
	return false
}

func captureUndoLocation(root Root, mount *os.Root, relative string) (undoLocation, error) {
	relative = filepath.ToSlash(relative)
	if !ValidTransferPath(relative) || relative == "" {
		return undoLocation{}, ErrUndoUnavailable
	}
	physical, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		return undoLocation{}, err
	}
	if err := verifyScanDirectory(mount, filepath.ToSlash(filepath.Dir(filepath.FromSlash(relative)))); err != nil {
		return undoLocation{}, err
	}
	info, err := mount.Lstat(".")
	if err != nil {
		return undoLocation{}, err
	}
	parent, err := mount.Lstat(filepath.Dir(filepath.FromSlash(relative)))
	if err != nil {
		return undoLocation{}, err
	}
	return undoLocation{root: root, relative: relative, physical: physical, mount: info, parent: parent}, nil
}

func (location undoLocation) openParent() (*os.Root, error) {
	mount, err := openPhysicalMount(location.root)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	current, err := captureUndoLocation(location.root, mount, location.relative)
	if err != nil || location.physical != current.physical || !os.SameFile(location.mount, current.mount) ||
		!os.SameFile(location.parent, current.parent) {
		return nil, ErrUndoChanged
	}
	parent, err := mount.OpenRoot(filepath.Dir(filepath.FromSlash(location.relative)))
	if err != nil {
		return nil, err
	}
	if err := checkedIdentity(parent, ".", location.parent, false); err != nil {
		_ = parent.Close()
		return nil, ErrUndoChanged
	}
	return parent, nil
}

func (location undoLocation) path() string {
	return filepath.Join(location.root.Path, filepath.FromSlash(location.relative))
}

func captureUndoItems(ctx context.Context, mount *os.Root, name string) ([]undoItem, error) {
	budget := transferTreeBudget{policy: TransferPolicy{FileMaxBytes: maxTransferPayloadBytes, ArchiveMaxBytes: maxTransferPayloadBytes}}
	var items []undoItem
	var hasher undoFileHasher
	info, err := mount.Lstat(name)
	if err != nil {
		return nil, err
	}
	add := func(root *os.Root, relative, itemPath string, observed fs.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := int64(0)
		if observed.Mode().IsRegular() {
			size = observed.Size()
		} else if !observed.IsDir() {
			return ErrUndoUnavailable
		}
		key := "asset"
		if relative != "." {
			key += "/" + relative
		}
		if err := budget.add(key, size); err != nil {
			return err
		}
		item := undoItem{relative: relative, info: observed}
		if observed.Mode().IsRegular() {
			digest, err := hasher.read(ctx, root, itemPath, observed, "")
			if err != nil {
				return err
			}
			item.digest = digest
		}
		items = append(items, item)
		return nil
	}
	if !info.IsDir() {
		err = add(mount, ".", name, info)
	} else {
		root, err := mount.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if err := walkUndoDirectory(ctx, root, ".", info, add); err != nil {
			return nil, err
		}
		err = checkUndoTree(ctx, root, items)
	}
	if err != nil {
		return nil, err
	}
	if err := checkUndoObservation(mount, name, items[0].info); err != nil {
		return nil, err
	}
	return items, nil
}

// Walk siblings through a single scoped directory handle. Yield that handle
// before descending so a deeply nested tree does not accumulate open roots.
func walkUndoDirectory(ctx context.Context, root *os.Root, relative string, expected fs.FileInfo,
	visit func(*os.Root, string, string, fs.FileInfo) error) error {
	if !fs.ValidPath(relative) {
		return &fs.PathError{Op: "readdir", Path: relative, Err: fs.ErrInvalid}
	}
	name := filepath.FromSlash(relative)
	directory, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer func() {
		if directory != nil {
			_ = directory.Close()
		}
	}()
	// Enumeration can report cached metadata. Capture the directory from its
	// scoped handle, then recheck that observation after walking the tree.
	current, err := directory.Lstat(".")
	if err != nil || !current.IsDir() || !os.SameFile(expected, current) || current.Mode() != expected.Mode() {
		return errors.Join(ErrUndoChanged, err)
	}
	if err := visit(root, relative, name, current); err != nil {
		return err
	}
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		observed, err := entry.Info()
		if err != nil {
			return err
		}
		child := path.Join(relative, entry.Name())
		if observed.IsDir() {
			if directory != nil {
				err := directory.Close()
				directory = nil
				if err != nil {
					return err
				}
			}
			if err := walkUndoDirectory(ctx, root, child, observed, visit); err != nil {
				return err
			}
			continue
		}
		if directory == nil {
			directory, err = openUndoDirectory(root, relative, current)
			if err != nil {
				return err
			}
		}
		if err := visit(directory, child, entry.Name(), observed); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func openUndoDirectory(root *os.Root, relative string, expected fs.FileInfo) (*os.Root, error) {
	directory, err := root.OpenRoot(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	if err := checkUndoObservation(directory, ".", expected); err != nil {
		_ = directory.Close()
		return nil, err
	}
	return directory, nil
}

func checkUndoTree(ctx context.Context, root *os.Root, items []undoItem) error {
	// Resolve full names again from the original asset root. A descendant
	// handle can keep reading its original inode after the directory moves.
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkUndoObservation(root, filepath.FromSlash(item.relative), item.info); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func matchUndoItems(ctx context.Context, mount *os.Root, name string, original []undoItem) error {
	current, err := captureUndoItems(ctx, mount, name)
	if err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	if len(current) != len(original) {
		return ErrUndoChanged
	}
	for index, before := range original {
		after := current[index]
		if before.relative != after.relative || !sameUndoObservation(before.info, after.info) || before.digest != after.digest {
			return ErrUndoChanged
		}
	}
	return nil
}

func watchUndo(ctx context.Context, root Root, mount *os.Root, name string) (undoLocation, []undoItem) {
	location, err := captureUndoLocation(root, mount, name)
	if err != nil {
		return undoLocation{}, nil
	}
	items, err := captureUndoItems(ctx, mount, name)
	if err != nil {
		return undoLocation{}, nil
	}
	return location, items
}

func captureUndoCopy(ctx context.Context, destination *os.Root, stage string, original []undoItem) []undoItem {
	if len(original) == 0 {
		return nil
	}
	items, err := captureUndoItems(ctx, destination, stage)
	if err != nil || len(items) != len(original) {
		return nil
	}
	for i, item := range items {
		source := original[i]
		if item.relative != source.relative || item.info.IsDir() != source.info.IsDir() ||
			item.digest != source.digest {
			return nil
		}
	}
	return items
}

func (f *Files) saveUndo(receipt Receipt, record undoRecord, mount *os.Root) Receipt {
	if len(record.items) == 0 || record.output.mount == nil ||
		checkedIdentity(mount, filepath.FromSlash(record.output.relative), record.items[0].info, true) != nil ||
		!undoRootAllowed(record.session, record.output.root) {
		return receipt
	}
	if f.undo == nil {
		f.undo = make(map[UndoToken]undoRecord)
	}
	if len(f.undoOrder) >= maxUndoReceipts {
		delete(f.undo, f.undoOrder[0])
		f.undoOrder = f.undoOrder[1:]
	}
	receipt.UndoToken = UndoToken(rand.Text())
	f.undo[receipt.UndoToken] = record
	f.undoOrder = append(f.undoOrder, receipt.UndoToken)
	return receipt
}

// Undo reverses the witnessed operation. A token is scoped to the Files
// instance and, when supplied at publication, the exact workspace session.
func (f *Files) Undo(ctx context.Context, session *Session, token UndoToken) (Receipt, error) {
	ctx, task, finish := startFileTask(ctx, session, "undo", "")
	defer finish()
	f.write.Lock()
	defer f.write.Unlock()
	task.Update("applying", 0, 0)
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if validRecoveryToken(token) {
		return f.restoreRecovery(ctx, session, token)
	}
	if validOperationToken(token) {
		return f.undoOperation(ctx, session, token)
	}
	record, exists := f.undo[token]
	if !exists || session != record.session || session != nil && session.Context.Err() != nil {
		return Receipt{}, ErrUndoUnavailable
	}
	from, err := record.output.openParent()
	if err != nil {
		return Receipt{}, errors.Join(ErrUndoChanged, err)
	}
	defer from.Close()
	name := filepath.Base(filepath.FromSlash(record.output.relative))
	if err := matchUndoItems(ctx, from, name, record.items); err != nil {
		return Receipt{}, err
	}
	path := record.output.path()
	switch record.action {
	case NewFolder:
		err = removeUndoOutput(ctx, from, name, record.items)
	case Copy, Move, Rename:
		if record.source.mount == nil {
			return Receipt{}, ErrUndoUnavailable
		}
		to, openErr := record.source.openParent()
		if openErr != nil {
			return Receipt{}, errors.Join(ErrUndoChanged, openErr)
		}
		defer to.Close()
		restored := filepath.Base(filepath.FromSlash(record.source.relative))
		switch record.action {
		case Copy:
			if err := matchUndoItems(ctx, to, restored, record.original); err != nil {
				return Receipt{}, err
			}
			err = removeUndoOutput(ctx, from, name, record.items)
		default:
			path = record.source.path()
			err = restoreUndoMove(ctx, from, name, to, restored, record.items)
		}
	default:
		return Receipt{}, ErrUndoUnavailable
	}
	if err != nil {
		return Receipt{}, err
	}
	delete(f.undo, token)
	for index, current := range f.undoOrder {
		if current == token {
			f.undoOrder = append(f.undoOrder[:index], f.undoOrder[index+1:]...)
			break
		}
	}
	return Receipt{Action: Undo, Path: path}, nil
}

func restoreUndoMove(ctx context.Context, from *os.Root, name string, to *os.Root, restored string, items []undoItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := moveUnoccupied(from, name, to, restored); err != nil {
		return err
	}
	if err := matchUndoItems(context.WithoutCancel(ctx), to, restored, items); err != nil {
		return errors.Join(err, moveUnoccupied(to, restored, from, name))
	}
	return nil
}

func removeUndoOutput(ctx context.Context, root *os.Root, name string, items []undoItem) error {
	stageName := ".gasset-undo-" + rand.Text()
	stage, identity, err := newRecoveryStage(root, stageName)
	if err != nil {
		return err
	}
	defer stage.Close()
	if err := restoreUndoMove(ctx, root, name, stage, recoveryAsset, items); err != nil {
		_ = removeEmptyRecoveryStage(root, stage, stageName, identity)
		return err
	}
	if err := removeOperationSnapshot(context.WithoutCancel(ctx), stage, recoveryAsset, items); err != nil {
		return fmt.Errorf("undo output was retained in %s: %w", stageName, err)
	}
	return removeEmptyRecoveryStage(root, stage, stageName, identity)
}
