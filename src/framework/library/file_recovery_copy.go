package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

func stageRecoveryCopy(ctx context.Context, source *os.Root, from string, destination *os.Root, to string, items []undoItem) (string, error) {
	copied, err := copyRecoveryAsset(ctx, source, from, destination, to, items)
	if err != nil {
		return "", err
	}
	return recoveryIdentity(destination, to, copied[0].info)
}

func copyRecoveryAsset(ctx context.Context, source *os.Root, from string, destination *os.Root, to string, items []undoItem) ([]undoItem, error) {
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item.info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return nil, errors.New("the recovery copy cannot preserve special permission bits")
		}
		if !item.info.IsDir() {
			continue
		}
		relative := filepath.FromSlash(item.relative)
		if err := checkedIdentity(source, filepath.Join(from, relative), item.info, true); err != nil {
			return nil, errors.Join(ErrSourceRevision, err)
		}
		if err := destination.Mkdir(filepath.Join(to, relative), 0o700); err != nil {
			return nil, err
		}
	}
	if err := copyRecoveryFiles(ctx, source, from, destination, to, items); err != nil {
		return nil, err
	}
	// Descendant creation changes directory timestamps. Seal children before
	// recording the metadata and syncing the directory that contains them.
	for i := len(items) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item := items[i]
		if !item.info.IsDir() {
			continue
		}
		name := filepath.Join(to, filepath.FromSlash(item.relative))
		if err := sealRecoveryDirectory(destination, name, item.info); err != nil {
			return nil, err
		}
	}
	copied, err := captureUndoItems(ctx, destination, to)
	if err != nil {
		return nil, err
	}
	if len(copied) != len(items) || recoveryDigest(copied) != recoveryDigest(items) {
		return nil, errors.New("the recovery copy could not preserve content and metadata")
	}
	if err := syncRecoveryDirectory(destination); err != nil {
		return nil, err
	}
	return copied, nil
}

func copyRecoveryFiles(ctx context.Context, source *os.Root, from string, destination *os.Root, to string, items []undoItem) error {
	// Group staged writes before syncing so file data and metadata that
	// share filesystem transactions can flush together. Every file still
	// syncs, and every worker exits before the next batch.
	for batch := range slices.Chunk(items, copyBatchSize) {
		if err := copyRecoveryBatch(ctx, source, from, destination, to, batch); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func copyRecoveryBatch(ctx context.Context, source *os.Root, from string, destination *os.Root, to string, items []undoItem) error {
	return copyFileBatch(ctx, items, func(ctx context.Context, item undoItem, syncFile stagedFileSync) error {
		if item.info.IsDir() {
			return nil
		}
		relative := filepath.FromSlash(item.relative)
		inputName, outputName := filepath.Join(from, relative), filepath.Join(to, relative)
		if err := checkedIdentity(source, inputName, item.info, true); err != nil {
			return errors.Join(ErrSourceRevision, err)
		}
		return copyRecoveryFile(ctx, source, inputName, destination, outputName, item.info, syncFile)
	})
}

func copyRecoveryFile(ctx context.Context, source *os.Root, from string, destination *os.Root, to string,
	observed fs.FileInfo, syncFile stagedFileSync) error {
	input, err := source.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !sameSource(observed, info) {
		return errors.Join(ErrSourceRevision, err)
	}
	return copyRegularFile(ctx, input, destination, to, 0o600, observed.Size(), func(output *os.File) error {
		return setCopyFileAttributes(destination, to, output, observed)
	}, syncFile)
}

func sealRecoveryDirectory(root *os.Root, name string, info fs.FileInfo) error {
	if err := setCopyDirectoryAttributes(root, name, info); err != nil {
		return err
	}
	directory, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer directory.Close()
	return syncRecoveryDirectory(directory)
}

func discardVerifiedRecoveryTree(ctx context.Context, root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	volume, err := recoveryVolume(root, ".")
	if err != nil {
		return err
	}
	err = fs.WalkDir(root.FS(), filepath.ToSlash(name), func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return ErrUndoChanged
		}
		actual, err := recoveryVolume(root, filepath.FromSlash(path))
		if err != nil {
			return err
		}
		if actual != volume {
			return errors.New("the recovery object contains another mounted volume")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := checkedIdentity(root, name, info, false); err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	return root.RemoveAll(name)
}

func recoveryVolume(root *os.Root, name string) (string, error) {
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return recoveryMountIdentity(file)
}
