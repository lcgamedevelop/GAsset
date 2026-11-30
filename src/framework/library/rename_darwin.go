package library

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameUnoccupied(source *os.File, from string, destination *os.File, to string) error {
	err := unix.RenameatxNp(int(source.Fd()), from, int(destination.Fd()), to, unix.RENAME_EXCL)
	if err == unix.EXDEV {
		return errCrossVolume
	}
	return err
}
