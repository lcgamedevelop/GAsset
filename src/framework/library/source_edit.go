package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrSourceRevision reports that a write's source snapshot no longer matches the file.
var ErrSourceRevision = errors.New("the source revision changed; read the current source and retry")

// SourceSnapshot is a physical source revision independent of catalog refreshes.
type SourceSnapshot struct {
	Revision string
	Body     []byte
	Receipt  *Receipt
}

// ReadSourceSnapshot reads an indexed path from this mount within the caller's byte budget.
func (r Root) ReadSourceSnapshot(ctx context.Context, relative string, limit int) (SourceSnapshot, error) {
	mount, err := openPhysicalMount(r)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer mount.Close()
	return readSourceSnapshot(ctx, mount, filepath.FromSlash(relative), limit)
}

// ReplaceSource shares admission with other workspace writes. It stages the exact
// accepted bytes and publishes only after rechecking the live source revision.
func (f *Files) ReplaceSource(ctx context.Context, root Root, relative, revision string, body []byte, limit int) (SourceSnapshot, error) {
	f.write.Lock()
	defer f.write.Unlock()
	if len(body) > limit || limit < 1 || revision == "" || !filepath.IsLocal(filepath.FromSlash(relative)) {
		return SourceSnapshot{}, errors.New("invalid source revision, path or size")
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer mount.Close()
	path := filepath.FromSlash(relative)
	if err := CheckInstallationWrite(filepath.Join(root.Path, path)); err != nil {
		return SourceSnapshot{}, err
	}
	parent, name := filepath.Dir(path), filepath.Base(path)
	if err := verifyScanDirectory(mount, filepath.ToSlash(parent)); err != nil {
		return SourceSnapshot{}, err
	}
	directory, err := mount.OpenRoot(parent)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer directory.Close()
	original, err := directory.Lstat(name)
	if err != nil {
		return SourceSnapshot{}, err
	}
	verify := func() error {
		if err := checkedIdentity(mount, path, original, true); err != nil {
			return ErrSourceRevision
		}
		latest, err := readSourceSnapshot(ctx, directory, name, limit)
		if err != nil {
			return err
		}
		if latest.Revision != revision {
			return ErrSourceRevision
		}
		return nil
	}
	if err := verify(); err != nil {
		return SourceSnapshot{}, err
	}
	stage := ".gasset-" + rand.Text()
	staged, err := prepareSourceReplacement(directory, stage, original.Mode().Perm(), body)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer directory.Remove(stage)
	if err := verify(); err != nil {
		return SourceSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return SourceSnapshot{}, err
	}
	if err := directory.Rename(stage, name); err != nil {
		return SourceSnapshot{}, err
	}
	return sourceSnapshot(staged, body), nil
}

func prepareSourceReplacement(directory *os.Root, stage string, mode fs.FileMode, body []byte) (fs.FileInfo, error) {
	return prepareReplacementFile(directory, stage, mode, func(file *os.File) error {
		_, err := file.Write(body)
		return err
	})
}

func prepareReplacementFile(directory *os.Root, stage string, mode fs.FileMode, write func(*os.File) error) (staged fs.FileInfo, err error) {
	file, err := directory.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return nil, err
	}
	created, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	defer func() {
		if err != nil && checkedIdentity(directory, stage, created, false) == nil {
			_ = directory.Remove(stage)
		}
	}()
	if err = write(file); err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		staged, err = file.Stat()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	return staged, nil
}

func readSourceSnapshot(ctx context.Context, mount *os.Root, path string, limit int) (SourceSnapshot, error) {
	return readSourceSnapshotMatching(ctx, mount, path, limit, nil)
}

func readSourceSnapshotMatching(ctx context.Context, mount *os.Root, path string, limit int,
	match func(*os.File, fs.FileInfo, []byte) error) (SourceSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return SourceSnapshot{}, err
	}
	if limit < 1 || !filepath.IsLocal(path) {
		return SourceSnapshot{}, errors.New("invalid mounted source or byte budget")
	}
	if err := verifyScanDirectory(mount, filepath.ToSlash(filepath.Dir(path))); err != nil {
		return SourceSnapshot{}, err
	}
	info, err := mount.Lstat(path)
	if err != nil {
		return SourceSnapshot{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return SourceSnapshot{}, errors.New("source is irregular or exceeds its read budget")
	}
	file, err := mount.Open(path)
	if err != nil {
		return SourceSnapshot{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameSource(info, opened) {
		return SourceSnapshot{}, ErrSourceRevision
	}
	data, err := io.ReadAll(io.LimitReader(cancelReader{ctx: ctx, source: file}, int64(limit)+1))
	if err != nil {
		return SourceSnapshot{}, err
	}
	if len(data) > limit {
		return SourceSnapshot{}, errors.New("source exceeds its read budget")
	}
	latest, err := mount.Lstat(path)
	if err != nil || !sameSource(opened, latest) {
		return SourceSnapshot{}, ErrSourceRevision
	}
	if match != nil {
		if err := match(file, latest, data); err != nil {
			return SourceSnapshot{}, err
		}
	}
	return sourceSnapshot(latest, data), ctx.Err()
}

func sameSource(previous, current fs.FileInfo) bool {
	return current.Mode().IsRegular() && os.SameFile(previous, current) &&
		previous.Size() == current.Size() && previous.ModTime().Equal(current.ModTime())
}

func sourceSnapshot(info fs.FileInfo, body []byte) SourceSnapshot {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%d:%d:%d\x00", info.ModTime().UnixNano(), info.Size(), info.Mode().Perm())
	_, _ = digest.Write(body)
	return SourceSnapshot{Revision: hex.EncodeToString(digest.Sum(nil)), Body: body}
}
