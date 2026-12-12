package library

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// OpenPhysical opens the mounted directory after checking its physical identity.
func (r Root) OpenPhysical() (*os.Root, error) {
	return openPhysicalMount(r)
}

func (r Root) Resolve(relative string) (string, error) {
	if relative == "" {
		relative = "."
	}
	if !filepath.IsLocal(filepath.FromSlash(relative)) {
		return "", errors.New("path is outside the workspace")
	}
	path, err := filepath.EvalSymlinks(filepath.Join(r.Path, filepath.FromSlash(relative)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(r.Path, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("path is outside the workspace")
	}
	return path, nil
}

// OpenRegularFile validates the mount and every path component for physical
// reads that require regular source files. The open handle stays owned by the caller.
func (r Root) OpenRegularFile(relative string) (*os.File, error) {
	if !validIgnorePath(relative) || !filepath.IsLocal(filepath.FromSlash(relative)) {
		return nil, errors.New("invalid mounted file path")
	}
	mount, err := openPhysicalMount(r)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	before, err := regularMountFileInfo(mount, relative)
	if err != nil {
		return nil, err
	}
	file, err := mount.Open(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) {
		_ = file.Close()
		return nil, errors.New("mounted source changed during open")
	}
	return file, nil
}

func regularMountFileInfo(mount *os.Root, relative string) (fs.FileInfo, error) {
	if err := verifyScanDirectory(mount, path.Dir(relative)); err != nil {
		return nil, err
	}
	info, err := mount.Lstat(filepath.FromSlash(relative))
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("mounted source is not a regular file")
	}
	return info, err
}

// ReadBounded reads a regular file inside this root and checks its byte budget.
func (r Root) ReadBounded(ctx context.Context, relative string, limit int) ([]byte, error) {
	if limit < 1 || !filepath.IsLocal(filepath.FromSlash(relative)) {
		return nil, errors.New("invalid mounted file or read budget")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mount, err := os.OpenRoot(r.Path)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	file, err := mount.Open(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, errors.New("mounted file is irregular or exceeds its read budget")
	}
	data, err := io.ReadAll(io.LimitReader(cancelReader{ctx: ctx, source: file}, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("mounted file exceeds its read budget")
	}
	return data, ctx.Err()
}

func ValidName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && filepath.IsLocal(name) &&
		filepath.Base(name) == name && name != "."
}

// ReplaceFile stages bytes on the destination volume before publishing them.
func ReplaceFile(path string, write func(*os.File) error) error {
	return ReplaceFileContext(context.Background(), path, write)
}

func ReplaceFileContext(ctx context.Context, path string, write func(*os.File) error) error {
	return writeFileContext(ctx, path, write, true)
}

// CreateFileContext publishes a complete file only if the destination is absent.
func CreateFileContext(ctx context.Context, path string, write func(*os.File) error) error {
	return writeFileContext(ctx, path, write, false)
}

// WriteMountedFileContext publishes an output inside the session's physical mounted folders.
func (s *Session) WriteMountedFileContext(ctx context.Context, path string, replace bool, write func(*os.File) error) error {
	if err := errors.Join(ctx.Err(), s.Context.Err()); err != nil {
		return err
	}
	root, relative, ok := mountedPath(s.Workspace.Roots, "", path)
	if !filepath.IsAbs(path) || !ok || relative == "." || !ValidTransferPath(relative) {
		return errors.New("the destination is outside the granted workspace")
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		return err
	}
	defer mount.Close()
	native := filepath.FromSlash(relative)
	directory := filepath.Dir(native)
	if err := verifyScanDirectory(mount, filepath.ToSlash(directory)); err != nil {
		return err
	}
	parent, err := mount.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer parent.Close()
	return writeRootFileContext(ctx, parent, filepath.Base(native), write, replace)
}

// CreateDirectoryContext prepares a private directory and publishes it as a
// unit, only if the destination is unoccupied.
func CreateDirectoryContext(ctx context.Context, path string, populate func(*os.Root) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name := filepath.Base(path)
	if !filepath.IsAbs(path) || !ValidName(name) {
		return errors.New("invalid directory destination")
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return createRootDirectory(ctx, parent, name, populate, nil)
}

func createRootDirectory(ctx context.Context, parent *os.Root, name string, populate func(*os.Root) error, check func() error) error {
	if err := CheckInstallationWrite(filepath.Join(parent.Name(), name)); err != nil {
		return err
	}
	if _, err := parent.Lstat(name); err == nil {
		return ErrConflict
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	stage := ".gasset-" + rand.Text()
	if err := parent.Mkdir(stage, 0o700); err != nil {
		return err
	}
	observed, err := parent.Lstat(stage)
	if err != nil {
		return err
	}
	defer func() {
		if checkedIdentity(parent, stage, observed, false) == nil {
			_ = parent.RemoveAll(stage)
		}
	}()
	root, err := parent.OpenRoot(stage)
	if err != nil {
		return err
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(observed, opened) {
		err = ErrSourceRevision
	}
	if err == nil {
		err = populate(root)
	}
	if err = errors.Join(err, root.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkedIdentity(parent, stage, observed, false); err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return moveUnoccupied(parent, stage, parent, name)
}

func writeFileContext(ctx context.Context, path string, write func(*os.File) error, replace bool) error {
	directory, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return writeRootFileContext(ctx, directory, filepath.Base(path), write, replace)
}

// ReplaceRootFileContext publishes a staged regular file inside an open directory.
func ReplaceRootFileContext(ctx context.Context, directory *os.Root, name string, write func(*os.File) error) error {
	return writeRootFileContext(ctx, directory, name, write, true)
}

func writeRootFileContext(ctx context.Context, directory *os.Root, name string, write func(*os.File) error, replace bool) error {
	return writeRootFileChecked(ctx, directory, name, write, replace, nil)
}

func writeRootFileChecked(ctx context.Context, directory *os.Root, name string, write func(*os.File) error, replace bool, check func() error) error {
	if err := CheckInstallationWrite(filepath.Join(directory.Name(), name)); err != nil {
		return err
	}
	if !ValidName(name) {
		return errors.New("invalid staged destination name")
	}
	stageName := ".gasset-" + rand.Text()
	stage, err := directory.OpenFile(stageName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer directory.Remove(stageName)
	err = write(stage)
	if err == nil {
		err = stage.Sync()
	}
	if err = errors.Join(err, stage.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	if !replace {
		return directory.Link(stageName, name)
	}
	return directory.Rename(stageName, name)
}

func validStoredID(value string) bool {
	if !ValidName(value) || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") {
		return false
	}
	for _, symbol := range value {
		if (symbol < 'a' || symbol > 'z') && (symbol < '0' || symbol > '9') &&
			symbol != '.' && symbol != '-' && symbol != '_' {
			return false
		}
	}
	return true
}
