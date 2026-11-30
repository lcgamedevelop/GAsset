package automation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func (b *transferBroker) downloadDirectory(ctx context.Context, req downloadRequest) (downloadReceipt, error) {
	if !b.permits(req.Root, req.Path) {
		return downloadReceipt{}, errors.New("permission_denied")
	}
	if err := b.take(ctx); err != nil {
		return downloadReceipt{}, err
	}
	defer func() { <-b.active }()
	source, err := b.session.CaptureTransferTree(ctx, req.Root, req.Path)
	if err != nil {
		return downloadReceipt{}, err
	}
	temp, err := b.createStage("directory.tar")
	if err != nil {
		return downloadReceipt{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(filepath.Dir(temp))
		}
	}()
	file, err := os.OpenFile(temp, os.O_WRONLY, 0)
	if err != nil {
		return downloadReceipt{}, err
	}
	defer file.Close()
	digest := sha256.New()
	if err := source.WriteTreeArchive(ctx, io.MultiWriter(file, digest), func(relative string) bool {
		return b.permits(req.Root, path.Join(req.Path, relative))
	}); err != nil {
		return downloadReceipt{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return downloadReceipt{}, err
	}
	if err := file.Close(); err != nil {
		return downloadReceipt{}, err
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	snapshot := &transferLease{stage: temp, size: info.Size(), charge: info.Size(), downloadTree: true, policy: policy,
		rootID: req.Root, directory: req.Path}
	id, err := b.save(snapshot)
	if err != nil {
		return downloadReceipt{}, err
	}
	published = true
	return downloadReceipt{id, source.Name(), info.Size(), hex.EncodeToString(digest.Sum(nil))}, nil
}

func (l *transferLease) readRange(ctx context.Context, offset int64, body []byte) error {
	if l.source != nil {
		return l.source.ReadRange(ctx, offset, body)
	}
	if err := ctx.Err(); err != nil || len(body) == 0 {
		return err
	}
	file, err := os.Open(l.stage)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.ReadAt(body, offset)
	return err
}

func (l *transferLease) uploadSource(ctx context.Context, file *os.File) (library.ImportSource, func(), error) {
	if !l.uploadTree {
		source, err := library.CaptureImportSource(l.stage)
		return source, func() {}, err
	}
	extraction, err := os.MkdirTemp(filepath.Dir(l.stage), ".gasset-tree-")
	if err != nil {
		return library.ImportSource{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(extraction) }
	owned := false
	defer func() {
		if !owned {
			cleanup()
		}
	}()
	name := filepath.Join(extraction, filepath.Base(l.stage))
	if err := os.Mkdir(name, 0700); err != nil {
		return library.ImportSource{}, nil, err
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		return library.ImportSource{}, nil, err
	}
	defer root.Close()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return library.ImportSource{}, nil, err
	}
	if err := library.ExtractTransferTree(ctx, file, root); err != nil {
		return library.ImportSource{}, nil, err
	}
	source, err := library.CaptureImportSource(name)
	if err != nil {
		return library.ImportSource{}, nil, err
	}
	owned = true
	return source, cleanup, nil
}
