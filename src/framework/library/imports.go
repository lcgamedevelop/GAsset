package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ImportSource is a regular file or directory expressly selected by the user.
// It carries filesystem identity and metadata so retries cannot silently copy a replacement.
type ImportSource struct {
	parent   folder
	info     fs.FileInfo
	session  *Session
	root     Root
	relative string
}

func (source ImportSource) Name() string { return source.info.Name() }

func (source ImportSource) IsDirectory() bool { return source.info != nil && source.info.IsDir() }

// ReadRegular verifies the selected local file before and after the read.
func (source ImportSource) ReadRegular(ctx context.Context, read func(*os.File, int64) error) error {
	if source.info == nil || !source.info.Mode().IsRegular() {
		return errors.New("select a regular file")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	scope, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		return err
	}
	defer scope.Close()
	if err := checkedIdentity(scope, ".", source.parent.info, false); err != nil {
		return err
	}
	if err := checkedIdentity(scope, source.Name(), source.info, true); err != nil {
		return err
	}
	file, err := scope.Open(source.Name())
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, source.info) || info.Size() != source.info.Size() || !info.ModTime().Equal(source.info.ModTime()) {
		return errors.New("the selected file changed")
	}
	if err := read(file, info.Size()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return checkedIdentity(scope, source.Name(), source.info, true)
}

// CaptureImportSource captures an external path chosen by a desktop file picker or drop.
func CaptureImportSource(path string) (ImportSource, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || !ValidName(filepath.Base(path)) {
		return ImportSource{}, errors.New("select an absolute path to a regular file or directory")
	}
	parent, err := openFolder(filepath.Dir(path))
	if err != nil {
		return ImportSource{}, err
	}
	scope, err := os.OpenRoot(parent.Path)
	if err != nil {
		return ImportSource{}, err
	}
	defer scope.Close()
	if err := checkedIdentity(scope, ".", parent.info, false); err != nil {
		return ImportSource{}, err
	}
	info, err := scope.Lstat(filepath.Base(path))
	if err != nil {
		return ImportSource{}, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return ImportSource{}, errors.New("select a regular file or directory")
	}
	return ImportSource{parent: parent, info: info}, nil
}

// CaptureIndexedImportSource binds a drag to the live workspace and catalog entry.
// The shown revision is optional when the visible row only carries an index ID.
func (s *Session) CaptureIndexedImportSource(ctx context.Context, shown Entry) (ImportSource, error) {
	entry, err := s.Catalog.Find(ctx, shown.ID)
	if err != nil {
		return ImportSource{}, err
	}
	if shown.Name != "" && (shown.Name != entry.Name || shown.Directory != entry.Directory) {
		return ImportSource{}, errors.New("the source changed; refresh the library")
	}
	if shown.RootID != "" && (shown.RootID != entry.RootID || shown.Relative != entry.Relative ||
		shown.Modified != entry.Modified || shown.Size != entry.Size || shown.Directory != entry.Directory) {
		return ImportSource{}, errors.New("the source changed; refresh the library")
	}
	for _, root := range s.Workspace.Roots {
		if root.ID != entry.RootID {
			continue
		}
		path, err := root.Resolve(entry.Relative)
		if err != nil {
			return ImportSource{}, err
		}
		// Resolve may follow a link. Require the indexed name and path to resolve to themselves.
		if path != filepath.Join(root.Path, filepath.FromSlash(entry.Relative)) {
			return ImportSource{}, errors.New("the source changed; refresh the library")
		}
		source, err := CaptureImportSource(path)
		if err != nil {
			return ImportSource{}, err
		}
		if source.info.IsDir() != entry.Directory || source.info.ModTime().UnixNano() != entry.Modified ||
			!entry.Directory && source.info.Size() != entry.Size {
			return ImportSource{}, errors.New("the source changed; refresh the library")
		}
		source.session, source.root, source.relative = s, root, entry.Relative
		return source, nil
	}
	return ImportSource{}, errors.New("the source is outside the workspace")
}

// ImportTarget pins a mounted destination directory and its workspace session.
type ImportTarget struct {
	session   *Session
	root      Root
	directory string
	info      fs.FileInfo
}

func (target ImportTarget) Path() string {
	return filepath.Join(target.root.Path, target.directory)
}

// CaptureImportTarget resolves a pane's open directory or the indexed directory
// selected by the drop. A directory row can be selected before its metadata loads.
func (s *Session) CaptureImportTarget(ctx context.Context, view ViewState, row Entry) (ImportTarget, error) {
	if row.ID != 0 {
		entry, err := s.Catalog.Find(ctx, row.ID)
		if err != nil {
			return ImportTarget{}, err
		}
		if !entry.Directory || row.RootID != "" &&
			(row.RootID != entry.RootID || row.Relative != entry.Relative || row.Modified != entry.Modified) {
			return ImportTarget{}, errors.New("the destination directory changed")
		}
		view.RootID, view.Directory = entry.RootID, entry.Relative
		row = entry
	}
	if view.Directory == "" {
		view.Directory = "."
	}
	for _, root := range s.Workspace.Roots {
		if root.ID != view.RootID {
			continue
		}
		scope, err := os.OpenRoot(root.Path)
		if err != nil {
			return ImportTarget{}, err
		}
		defer scope.Close()
		directory := filepath.FromSlash(view.Directory)
		info, err := scope.Lstat(directory)
		if err != nil {
			return ImportTarget{}, err
		}
		if !info.IsDir() || row.ID != 0 && info.ModTime().UnixNano() != row.Modified {
			return ImportTarget{}, errors.New("the destination directory changed")
		}
		return ImportTarget{session: s, root: root, directory: directory, info: info}, nil
	}
	return ImportTarget{}, errors.New("the destination is outside the workspace")
}

// Import uses the same staged, exclusive publication as an indexed copy.
func (f *Files) Import(ctx context.Context, source ImportSource, target ImportTarget, keepBoth bool) (Receipt, error) {
	return f.TransferSelection(ctx, source, target, Copy, keepBoth)
}

// TransferSelection publishes a selected copy or a move within one live workspace.
func (f *Files) TransferSelection(ctx context.Context, source ImportSource, target ImportTarget, action Action, keepBoth bool) (Receipt, error) {
	return f.transferSelection(ctx, source, target, action, selectionOptions{keepBoth: keepBoth})
}

// PasteSelection lets an explicit paste use the normal conflict policy even in the source folder.
func (f *Files) PasteSelection(ctx context.Context, source ImportSource, target ImportTarget, action Action, keepBoth bool) (Receipt, error) {
	return f.transferSelection(ctx, source, target, action, selectionOptions{keepBoth: keepBoth, paste: true})
}

// ImportVerified publishes only the selected revision that matched the plan.
func (f *Files) ImportVerified(ctx context.Context, source ImportSource, target ImportTarget, keepBoth bool, proof, requestKey string) (Receipt, error) {
	if !validSourceEditRevision(proof) {
		return Receipt{}, ErrSourceRevision
	}
	return f.transferSelection(ctx, source, target, Copy, selectionOptions{keepBoth: keepBoth, paste: true, proof: proof, requestKey: requestKey})
}

// MoveWorkspaceSelection uses the journaled native move between two already
// authorized mounts. A cross-volume error lets the caller arrange a verified copy.
func (f *Files) MoveWorkspaceSelection(ctx context.Context, source ImportSource, target ImportTarget,
	keepBoth bool, proof, requestKey string) (Receipt, error) {
	if source.session == nil || !validSourceEditRevision(proof) || requestKey == "" {
		return Receipt{}, ErrSourceRevision
	}
	return f.transferSelection(ctx, source, target, Move, selectionOptions{keepBoth: keepBoth, paste: true, proof: proof, requestKey: requestKey})
}

func IsCrossVolumeMove(err error) bool { return errors.Is(err, errCrossVolume) }

type selectionOptions struct {
	keepBoth, paste   bool
	proof, requestKey string
	verifyTarget      func(*os.Root, string) error
}

func (f *Files) transferSelection(ctx context.Context, source ImportSource, target ImportTarget,
	action Action, options selectionOptions) (Receipt, error) {
	kind := string(action)
	if source.session == nil && action == Copy {
		kind = "import"
	}
	sourceName := ""
	if source.info != nil {
		sourceName = source.Name()
	}
	ctx, task, finish := startFileTask(ctx, target.session, kind, sourceName)
	defer finish()
	f.write.Lock()
	defer f.write.Unlock()
	task.Update("applying", 0, 0)
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if source.info == nil || target.info == nil || target.session == nil {
		return Receipt{}, errors.New("invalid file import")
	}
	if err := CheckInstallationWrite(filepath.Join(target.Path(), source.Name())); err != nil {
		return Receipt{}, err
	}
	if action == Move {
		if err := CheckInstallationWrite(filepath.Join(source.parent.Path, source.Name())); err != nil {
			return Receipt{}, err
		}
	}
	acrossWorkspaces := action == Move && source.session != nil && source.session != target.session && options.requestKey != "" && options.proof != ""
	if action != Copy && (action != Move || source.session != target.session && !acrossWorkspaces) {
		return Receipt{}, errors.New("moving the selected item requires the same workspace session")
	}
	if err := target.session.Context.Err(); err != nil {
		return Receipt{}, err
	}
	from, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		if options.verifyTarget != nil {
			err = ErrPastePreview
		}
		return Receipt{}, err
	}
	defer from.Close()
	name := source.Name()
	verifySource := func() error {
		if source.session != nil && source.session.Context.Err() != nil {
			return source.session.Context.Err()
		}
		if err := checkedIdentity(from, ".", source.parent.info, false); err != nil {
			return err
		}
		return checkedIdentity(from, name, source.info, true)
	}
	if err := verifySource(); err != nil {
		if options.verifyTarget != nil && source.session.Context.Err() == nil {
			err = ErrPastePreview
		}
		return Receipt{}, err
	}
	root, err := openPhysicalMount(target.root)
	if err != nil {
		return Receipt{}, err
	}
	defer root.Close()
	if err := verifyScanDirectory(root, filepath.ToSlash(target.directory)); err != nil {
		return Receipt{}, err
	}
	destination, err := root.OpenRoot(target.directory)
	if err != nil {
		return Receipt{}, err
	}
	defer destination.Close()
	if err := checkedIdentity(destination, ".", target.info, false); err != nil {
		if options.verifyTarget != nil {
			err = ErrPastePreview
		}
		return Receipt{}, err
	}
	if options.verifyTarget != nil {
		if err := options.verifyTarget(destination, name); err != nil {
			return Receipt{}, err
		}
		ctx = context.WithValue(ctx, publicationGuardKey{}, func() error {
			return options.verifyTarget(destination, name)
		})
	}
	if !options.paste && source.session != nil && os.SameFile(source.parent.info, target.info) {
		return Receipt{}, nil
	}
	if acrossWorkspaces && os.SameFile(source.parent.info, target.info) {
		return Receipt{}, ErrSourceRevision
	}
	if source.info.IsDir() {
		path, err := target.root.Resolve(filepath.ToSlash(target.directory))
		if err != nil {
			return Receipt{}, err
		}
		if relative, err := filepath.Rel(filepath.Join(source.parent.Path, name), path); err == nil && filepath.IsLocal(relative) {
			return Receipt{}, errors.New("a folder cannot be copied into itself")
		}
	}
	origin, original := watchUndo(ctx, source.parent.Root, from, name)
	if options.proof != "" && (len(original) == 0 || selectionTransferProof(original) != options.proof) {
		return Receipt{}, ErrSourceRevision
	}
	var publication *publicationRequest
	if options.requestKey != "" {
		publication = newPublicationRequest(target.session, options.requestKey, action, target.root,
			filepath.ToSlash(target.directory), name, options.keepBoth, options.proof)
		if acrossWorkspaces {
			publication.peer = source.session
		}
		if receipt, found, err := f.resumePublication(ctx, target.session, publication); found || err != nil {
			return receipt, err
		}
	}
	to, err := availableName(destination, ".", name, options.keepBoth)
	if err != nil {
		return Receipt{}, err
	}
	verify := func() error {
		if err := verifySource(); err != nil {
			return err
		}
		fresh, err := openPhysicalMount(target.root)
		if err != nil {
			return err
		}
		defer fresh.Close()
		if err := checkedIdentity(fresh, target.directory, target.info, false); err != nil {
			return err
		}
		if options.verifyTarget != nil {
			if err := options.verifyTarget(destination, name); err != nil {
				return err
			}
		}
		return target.session.Context.Err()
	}
	output, _ := captureUndoLocation(target.root, root, filepath.Join(target.directory, to))
	inWorkspace := source.session == target.session && source.root.ID != ""
	record := undoRecord{session: target.session, action: action, output: output, source: origin,
		externalSource: action == Copy && !inWorkspace, sourceSession: source.session, publication: publication}
	if inWorkspace || acrossWorkspaces {
		mount, err := openPhysicalMount(source.root)
		if err != nil {
			return Receipt{}, err
		}
		mounted, locErr := captureUndoLocation(source.root, mount, source.relative)
		err = errors.Join(locErr, mount.Close())
		if err != nil {
			return Receipt{}, err
		}
		if !os.SameFile(source.parent.info, mounted.parent) {
			return Receipt{}, ErrSourceRevision
		}
		record.source = mounted
	}
	receipt := Receipt{Action: action, Path: filepath.Join(target.Path(), to)}
	if action == Move {
		if err := verify(); err != nil {
			return Receipt{}, err
		}
		if err := ctx.Err(); err != nil {
			return Receipt{}, err
		}
		record.items = original
		if inWorkspace || acrossWorkspaces {
			return f.publishOperation(ctx, from, name, root, filepath.Join(target.directory, to), receipt, record)
		}
		if err := moveUnoccupied(from, name, destination, to); err != nil {
			return Receipt{}, err
		}
		return f.saveUndo(receipt, record, root), nil
	}
	record.original = original
	var result Receipt
	err = publishCopy(ctx, from, name, destination, to, source.info.IsDir(), func(stage string) error {
		record.items = captureUndoCopy(ctx, destination, stage, original)
		if len(original) != 0 && len(record.items) == 0 {
			return ErrSourceRevision
		}
		if err := verify(); err != nil {
			return err
		}
		var err error
		result, err = f.publishOperation(ctx, destination, stage, root,
			filepath.Join(target.directory, to), receipt, record)
		return err
	})
	return result, err
}

func checkedIdentity(root *os.Root, path string, observed fs.FileInfo, checkContent bool) error {
	current, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(observed, current) || observed.Mode().Type() != current.Mode().Type() ||
		checkContent && (observed.Size() != current.Size() || !observed.ModTime().Equal(current.ModTime())) {
		return errors.New("the file or directory changed")
	}
	return nil
}
