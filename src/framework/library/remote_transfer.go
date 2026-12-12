package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ValidTransferPath accepts a portable path within an exported mount.
func ValidTransferPath(relative string) bool {
	if relative == "" {
		return true
	}
	if len(relative) > 4096 || path.Clean(relative) != relative || path.IsAbs(relative) {
		return false
	}
	for part := range strings.SplitSeq(relative, "/") {
		if part == ".." || !ValidName(part) || strings.ContainsAny(part, "\\:\x00") {
			return false
		}
		if protectedTransferComponent(part) {
			return false
		}
	}
	return true
}

func protectedTransferComponent(component string) bool {
	lower := strings.ToLower(component)
	return lower == ".git" || lower == ".svn" || strings.HasPrefix(lower, ".gasset")
}

// TransferSource pins a regular file's scope, location and revision.
type TransferSource struct {
	root Root
	path string
	info fs.FileInfo
}

func (s *Session) CaptureTransferSource(ctx context.Context, rootID, relative string, maxBytes int64) (TransferSource, error) {
	if relative == "" || !ValidTransferPath(relative) {
		return TransferSource{}, errors.New("invalid transfer source path")
	}
	entry, err := s.Catalog.findEntry(ctx, "e.root = ? AND e.path = ? AND e.directory = 0", rootID, relative)
	if err != nil {
		return TransferSource{}, err
	}
	for _, root := range s.Workspace.Roots {
		if root.ID != rootID {
			continue
		}
		mount, err := os.OpenRoot(root.Path)
		if err != nil {
			return TransferSource{}, err
		}
		defer mount.Close()
		native := filepath.FromSlash(relative)
		if err := verifyScanDirectory(mount, filepath.ToSlash(filepath.Dir(native))); err != nil {
			return TransferSource{}, err
		}
		info, err := mount.Lstat(native)
		if err != nil {
			return TransferSource{}, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxBytes || info.Size() != entry.Size ||
			info.ModTime().UnixNano() != entry.Modified {
			return TransferSource{}, ErrSourceRevision
		}
		return TransferSource{root: root, path: native, info: info}, ctx.Err()
	}
	return TransferSource{}, errors.New("root is outside the granted workspace")
}

func (s TransferSource) Name() string { return s.info.Name() }
func (s TransferSource) Size() int64  { return s.info.Size() }

func (s TransferSource) SHA256(ctx context.Context) (string, error) {
	digest := sha256.New()
	err := s.read(ctx, func(file *os.File) error {
		size, err := io.Copy(digest, io.LimitReader(cancelReader{ctx: ctx, source: file}, s.Size()+1))
		if err == nil && size != s.Size() {
			return ErrSourceRevision
		}
		return err
	})
	return hex.EncodeToString(digest.Sum(nil)), err
}

func (s TransferSource) ReadRange(ctx context.Context, offset int64, body []byte) error {
	return s.read(ctx, func(file *os.File) error {
		if len(body) == 0 {
			return nil
		}
		_, err := file.ReadAt(body, offset)
		return err
	})
}

func (s TransferSource) read(ctx context.Context, use func(*os.File) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mount, err := os.OpenRoot(s.root.Path)
	if err != nil {
		return err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, filepath.ToSlash(filepath.Dir(s.path))); err != nil {
		return err
	}
	if err := checkedIdentity(mount, s.path, s.info, true); err != nil {
		return ErrSourceRevision
	}
	file, err := mount.Open(s.path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !sameSource(s.info, opened) {
		return ErrSourceRevision
	}
	if err := use(file); err != nil {
		return err
	}
	if err := checkedIdentity(mount, s.path, s.info, true); err != nil {
		return ErrSourceRevision
	}
	return ctx.Err()
}

func (s *Session) CaptureTransferTarget(ctx context.Context, root, directory string) (ImportTarget, error) {
	if !ValidTransferPath(directory) {
		return ImportTarget{}, errors.New("invalid transfer destination path")
	}
	folder := directory
	if folder == "" {
		folder = "."
	}
	if _, err := s.ResolveFolder(ctx, root, folder); err != nil {
		return ImportTarget{}, err
	}
	return s.CaptureImportTarget(ctx, ViewState{RootID: root, Directory: directory}, Entry{})
}

// StableIdentity identifies the physical directory pinned by the import target.
func (target ImportTarget) StableIdentity() (string, error) {
	mount, err := openPhysicalMount(target.root)
	if err != nil {
		return "", err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, filepath.ToSlash(target.directory)); err != nil {
		return "", err
	}
	return recoveryIdentity(mount, target.directory, target.info)
}
