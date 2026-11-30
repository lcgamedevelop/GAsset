package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// PasteReview pins the displayed source and original destination name.
type PasteReview struct {
	source   ImportSource
	target   ImportTarget
	action   Action
	proof    string
	occupant fs.FileInfo
}

func (review PasteReview) Name() string   { return review.source.Name() }
func (review PasteReview) Action() Action { return review.action }
func (review PasteReview) Conflict() bool { return review.occupant != nil }
func (review PasteReview) Location() FileViewLocation {
	directory := filepath.ToSlash(review.target.directory)
	if directory == "." {
		directory = ""
	}
	return FileViewLocation{RootID: review.target.root.ID, Directory: directory}
}

func ReviewPaste(ctx context.Context, source ImportSource, target ImportTarget, action Action) (PasteReview, error) {
	if source.info == nil || target.info == nil || source.session == nil || source.session != target.session ||
		(action != Copy && action != Move) {
		return PasteReview{}, ErrSourceRevision
	}
	if source.IsDirectory() {
		relative, err := filepath.Rel(filepath.Join(source.parent.Path, source.Name()), target.Path())
		if err != nil || filepath.IsLocal(relative) {
			return PasteReview{}, errors.New("a folder cannot be copied into itself")
		}
	}
	mount, err := openPhysicalMount(target.root)
	if err != nil {
		return PasteReview{}, err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, filepath.ToSlash(target.directory)); err != nil {
		return PasteReview{}, err
	}
	destination, err := mount.OpenRoot(target.directory)
	if err != nil {
		return PasteReview{}, err
	}
	defer destination.Close()
	if err := checkedIdentity(destination, ".", target.info, false); err != nil {
		return PasteReview{}, err
	}
	occupant, err := destination.Lstat(source.Name())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return PasteReview{}, err
	}
	proof, err := source.TransferProof(ctx)
	if err != nil {
		return PasteReview{}, err
	}
	return PasteReview{source: source, target: target, action: action, proof: proof, occupant: occupant}, nil
}

// PasteReviewed uses the normal file service after rechecking the review
// under its shared write coordination.
func (f *Files) PasteReviewed(ctx context.Context, review PasteReview, keepBoth bool, requestKey string, authorize func() error) (Receipt, error) {
	verify := func(destination *os.Root, name string) error {
		if err := authorize(); err != nil {
			return err
		}
		info, err := destination.Lstat(name)
		if review.occupant == nil && errors.Is(err, fs.ErrNotExist) ||
			review.occupant != nil && err == nil && sameUndoObservation(review.occupant, info) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return ErrPastePreview
	}
	receipt, err := f.transferSelection(ctx, review.source, review.target, review.action,
		selectionOptions{keepBoth: keepBoth, paste: true, proof: review.proof, requestKey: requestKey, verifyTarget: verify})
	if receipt.Path == "" && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUndoChanged)) {
		err = ErrPastePreview
	}
	return receipt, err
}

type publicationGuardKey struct{}

func checkPublicationGuard(ctx context.Context) error {
	if guard, ok := ctx.Value(publicationGuardKey{}).(func() error); ok {
		return guard()
	}
	return nil
}
