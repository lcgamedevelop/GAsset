//go:build darwin

package library

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func syncStagedFiles(files []*os.File) (bool, error) {
	if len(files) < 2 {
		return false, nil
	}
	representative := files[0]
	var mount unix.Statfs_t
	if err := unix.Fstatfs(int(representative.Fd()), &mount); err != nil ||
		unix.ByteSliceToString(mount.Fstypename[:]) != "apfs" || mount.Flags&unix.MNT_LOCAL == 0 {
		return false, nil
	}
	var baseline unix.Stat_t
	if err := unix.Fstat(int(representative.Fd()), &baseline); err != nil || baseline.Mode&unix.S_IFMT != unix.S_IFREG {
		return false, nil
	}
	for _, file := range files[1:] {
		var observed unix.Stat_t
		if err := unix.Fstat(int(file.Fd()), &observed); err != nil ||
			observed.Dev != baseline.Dev || observed.Mode&unix.S_IFMT != unix.S_IFREG {
			return false, nil
		}
	}
	// Wait for each vnode to send its writes and metadata to the shared
	// device before asking that device to flush its entire write cache.
	for _, file := range files {
		err := retryCopySync(func() error { return unix.Fsync(int(file.Fd())) })
		if err != nil {
			return true, &os.PathError{Op: "fsync", Path: file.Name(), Err: err}
		}
	}
	err := retryCopySync(func() error {
		_, err := unix.FcntlInt(representative.Fd(), unix.F_FULLFSYNC, 0)
		return err
	})
	if errors.Is(err, unix.ENOTSUP) {
		return false, nil
	}
	if err != nil {
		return true, &os.PathError{Op: "full sync", Path: representative.Name(), Err: err}
	}
	return true, nil
}

func retryCopySync(call func() error) error {
	for {
		err := call()
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
