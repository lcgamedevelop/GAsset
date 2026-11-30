package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync"
)

const copyBatchSize = 32

type stagedFileSync func(*os.File) error

// Keep staged descriptors open until all writes and their metadata are ready.
// Every worker joins before its caller seals directories or publishes a tree.
func copyFileBatch[T any](ctx context.Context, items []T, copyOne func(context.Context, T, stagedFileSync) error) error {
	copyCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	files := make([]*os.File, len(items))
	syncReady := make(chan struct{})
	grouped := false
	var workers, readyToSync sync.WaitGroup
	readyToSync.Add(len(items))
	for index, item := range items {
		workers.Go(func() {
			markReady := sync.OnceFunc(readyToSync.Done)
			defer markReady()
			if copyCtx.Err() != nil {
				return
			}
			if err := copyOne(copyCtx, item, func(output *os.File) error {
				files[index] = output
				markReady()
				<-syncReady
				if grouped {
					return nil
				}
				return output.Sync()
			}); err != nil {
				cancel(err)
			}
		})
	}
	readyToSync.Wait()
	var syncErr error
	if copyCtx.Err() == nil {
		prepared := slices.DeleteFunc(files, func(file *os.File) bool { return file == nil })
		grouped, syncErr = syncStagedFiles(prepared)
	}
	close(syncReady)
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.Join(context.Cause(copyCtx), syncErr)
}

func setCopyFileAttributes(root *os.Root, name string, file *os.File, info fs.FileInfo) error {
	modified := info.ModTime()
	if err := root.Chtimes(name, modified, modified); err != nil {
		return err
	}
	return file.Chmod(info.Mode().Perm())
}

func setCopyDirectoryAttributes(root *os.Root, name string, info fs.FileInfo) error {
	modified := info.ModTime()
	if err := root.Chtimes(name, modified, modified); err != nil {
		return err
	}
	return root.Chmod(name, info.Mode().Perm())
}

func changeCopyDirectoryMode(root *os.Root, name string, expected fs.FileInfo, mode fs.FileMode) error {
	directory, err := root.Open(name)
	if err != nil {
		return err
	}
	defer directory.Close()
	current, err := directory.Stat()
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(expected, current) {
		return ErrUndoChanged
	}
	return directory.Chmod(mode)
}
