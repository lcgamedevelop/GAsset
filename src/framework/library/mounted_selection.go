package library

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
)

// CaptureMountedSelection pins a physical path even before it is indexed.
func (s *Session) CaptureMountedSelection(ctx context.Context, rootID, relative string) (ImportSource, error) {
	if relative == "" || !ValidTransferPath(relative) {
		return ImportSource{}, ErrSourceRevision
	}
	directory := path.Dir(relative)
	if directory == "." {
		directory = ""
	}
	target, err := s.CaptureTransferTarget(ctx, rootID, directory)
	if err != nil {
		return ImportSource{}, err
	}
	source, err := CaptureImportSource(filepath.Join(target.Path(), path.Base(relative)))
	if err != nil {
		return ImportSource{}, err
	}
	if !os.SameFile(source.parent.info, target.info) {
		return ImportSource{}, ErrSourceRevision
	}
	source.session, source.root, source.relative = s, target.root, relative
	return source, nil
}

// TransferProof covers the full physical selection and refuses unreadable or
// unsupported descendants. It can be used to guard publication or retirement.
func (source ImportSource) TransferProof(ctx context.Context) (string, error) {
	if source.info == nil {
		return "", ErrSourceRevision
	}
	parent, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if err := checkedIdentity(parent, ".", source.parent.info, false); err != nil {
		return "", ErrSourceRevision
	}
	items, err := captureUndoItems(ctx, parent, source.Name())
	if err != nil || len(items) == 0 || !sameUndoObservation(source.info, items[0].info) {
		return "", errors.Join(ErrSourceRevision, err)
	}
	return selectionTransferProof(items), nil
}

func selectionTransferProof(items []undoItem) string {
	if len(items) == 1 && items[0].info.Mode().IsRegular() {
		return hex.EncodeToString(items[0].digest[:])
	}
	entries := make([]transferFingerprintEntry, 0, len(items)-1)
	for _, item := range items[1:] {
		entry := transferFingerprintEntry{name: item.relative}
		if item.info.IsDir() {
			entry.name += "/"
		} else {
			entry.size, entry.digest = item.info.Size(), hex.EncodeToString(item.digest[:])
		}
		entries = append(entries, entry)
	}
	return transferFingerprintDigest(entries, nil)
}

// RetireVerified uses the normal recoverable deletion journal after verifying
// the original mounted selection, including every byte in a directory.
func (f *Files) RetireVerified(ctx context.Context, source ImportSource, proof string) (Receipt, error) {
	f.write.Lock()
	defer f.write.Unlock()
	return f.retireVerifiedLocked(ctx, source, proof, nil)
}

func (f *Files) retireVerifiedLocked(ctx context.Context, source ImportSource, proof string, verifyDestination func() error) (Receipt, error) {
	if source.info == nil || source.session == nil || !validSourceEditRevision(proof) ||
		!undoRootAllowed(source.session, source.root) {
		return Receipt{}, ErrSourceRevision
	}
	return f.executeLocked(ctx, FileRequest{
		Action: Delete, Session: source.session, SourceRoot: source.root, SourceSelection: source,
		Source: Entry{RootID: source.root.ID, Relative: source.relative, Name: source.Name(),
			Directory: source.IsDirectory(), Size: source.info.Size(), Modified: source.info.ModTime().UnixNano()},
		expectedSelectionProof: proof,
		beforeRetirement:       verifyDestination,
	})
}
