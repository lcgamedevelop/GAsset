package library

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
)

// TransferDestination pins a folder selected by the user for a download.
type TransferDestination struct {
	root *os.Root
}

func OpenTransferDestination(directory string) (*TransferDestination, error) {
	if !filepath.IsAbs(directory) {
		return nil, errors.New("select an absolute download directory")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	return &TransferDestination{root}, nil
}

func (d *TransferDestination) Close() error { return d.root.Close() }

func (d *TransferDestination) Path() string { return d.root.Name() }

func (d *TransferDestination) Identity() (os.FileInfo, error) { return d.root.Stat(".") }

func (d *TransferDestination) StableIdentity() (string, error) {
	return recoveryIdentity(d.root, ".", nil)
}

func (d *TransferDestination) DirectoryIdentity(relative string) (string, error) {
	if !ValidTransferPath(relative) {
		return "", errors.New("invalid relative download directory")
	}
	if relative == "" {
		return d.StableIdentity()
	}
	if err := verifyScanDirectory(d.root, relative); err != nil {
		return "", err
	}
	return recoveryIdentity(d.root, filepath.FromSlash(relative), nil)
}

func (d *TransferDestination) Names(ctx context.Context, relative string) ([]string, error) {
	if !ValidTransferPath(relative) {
		return nil, errors.New("invalid relative download directory")
	}
	if relative == "" {
		relative = "."
	}
	if err := verifyScanDirectory(d.root, relative); err != nil {
		return nil, err
	}
	file, err := d.root.Open(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := file.ReadDir(128)
		for _, entry := range batch {
			if ValidTransferPath(entry.Name()) {
				names = append(names, entry.Name())
				if len(names) > TransferTreeMaxEntries {
					return nil, ErrTransferTreeBudget
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (d *TransferDestination) parent(relative string) (*os.Root, string, error) {
	if relative == "" || !ValidTransferPath(relative) {
		return nil, "", errors.New("invalid relative download path")
	}
	folder := path.Dir(relative)
	if err := verifyScanDirectory(d.root, folder); err != nil {
		return nil, "", err
	}
	parent, err := d.root.OpenRoot(filepath.FromSlash(folder))
	return parent, path.Base(relative), err
}

func (d *TransferDestination) Fingerprint(ctx context.Context, relative string) (TransferFingerprint, error) {
	parent, name, err := d.parent(relative)
	if errors.Is(err, os.ErrNotExist) {
		return TransferFingerprint{}, nil
	}
	if err != nil {
		return TransferFingerprint{}, err
	}
	defer parent.Close()
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return TransferFingerprint{}, nil
	}
	if err != nil {
		return TransferFingerprint{}, err
	}
	if info.IsDir() {
		return TransferFingerprint{Exists: true, Directory: true}, nil
	}
	if !info.Mode().IsRegular() {
		return TransferFingerprint{}, errors.New("download destination contains an unsupported link or file")
	}
	file, err := parent.Open(name)
	if err != nil {
		return TransferFingerprint{}, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !sameSource(info, actual) {
		return TransferFingerprint{}, ErrSourceRevision
	}
	digest, err := transferContentDigest(ctx, file, info.Size())
	if err != nil {
		return TransferFingerprint{}, err
	}
	if err := checkedIdentity(parent, name, info, true); err != nil {
		return TransferFingerprint{}, ErrSourceRevision
	}
	return TransferFingerprint{Exists: true, Bytes: info.Size(), SHA256: digest}, nil
}

func (d *TransferDestination) CreateDirectory(ctx context.Context, relative, parentIdentity string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	parent, name, err := d.parent(relative)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	verify := func() error { return d.verifyParent(relative, parentIdentity, parent) }
	if err := verify(); err != nil {
		return "", err
	}
	var identity string
	err = createRootDirectory(ctx, parent, name, func(root *os.Root) error {
		var err error
		identity, err = recoveryIdentity(root, ".", nil)
		return err
	}, verify)
	return identity, err
}

func (d *TransferDestination) CreateArchive(ctx context.Context, relative, parentIdentity string, archive io.Reader) error {
	parent, name, err := d.parent(relative)
	if err != nil {
		return err
	}
	defer parent.Close()
	verify := func() error { return d.verifyParent(relative, parentIdentity, parent) }
	if err := verify(); err != nil {
		return err
	}
	return createRootDirectory(ctx, parent, name, func(root *os.Root) error {
		return ExtractTransferTree(ctx, archive, root)
	}, verify)
}

func (d *TransferDestination) AvailableFilePath(relative, parentIdentity string) (string, error) {
	parent, name, err := d.parent(relative)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if err := d.verifyParent(relative, parentIdentity, parent); err != nil {
		return "", err
	}
	name, err = availableName(parent, ".", name, true)
	if err != nil {
		return "", err
	}
	return path.Join(path.Dir(relative), name), nil
}

func (d *TransferDestination) CreateFile(ctx context.Context, relative, parentIdentity string, keepBoth bool, write func(*os.File) error) (string, error) {
	parent, name, err := d.parent(relative)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	verify := func() error { return d.verifyParent(relative, parentIdentity, parent) }
	if err := verify(); err != nil {
		return "", err
	}
	name, err = availableName(parent, ".", name, keepBoth)
	if err != nil {
		return "", err
	}
	if err := writeRootFileChecked(ctx, parent, name, write, false, verify); err != nil {
		return "", err
	}
	return path.Join(path.Dir(relative), name), nil
}

func (d *TransferDestination) verifyParent(relative, expected string, opened *os.Root) error {
	identity, err := recoveryIdentity(opened, ".", nil)
	if err != nil || expected == "" || identity != expected {
		return ErrSourceRevision
	}
	folder := path.Dir(relative)
	if folder == "." {
		folder = ""
	}
	reachable, err := d.DirectoryIdentity(folder)
	if err != nil || reachable != identity {
		return ErrSourceRevision
	}
	return nil
}
