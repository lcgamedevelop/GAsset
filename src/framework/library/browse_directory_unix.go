//go:build darwin || linux

package library

import (
	"os"

	"golang.org/x/sys/unix"
)

func openLinkDirectory(mount *os.Root, name string) (*os.File, error) {
	directory, err := mount.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	// Go eagerly stats every entry from os.Root.ReadDir. A duplicate of
	// the already scoped directory handle lets ReadDir use dirent types.
	// This caller uses Name and Type only, never the lazy Info method.
	fd, err := unix.FcntlInt(directory.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), directory.Name()), nil
}
