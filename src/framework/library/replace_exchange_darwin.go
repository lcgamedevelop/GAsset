package library

import (
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func exchangeReplaceNames(left *os.File, name string, right *os.File, staged string) error {
	err := unix.RenameatxNp(int(left.Fd()), name, int(right.Fd()), staged, unix.RENAME_SWAP)
	runtime.KeepAlive(left)
	runtime.KeepAlive(right)
	if err == unix.ENOTSUP || err == unix.EINVAL || err == unix.EXDEV || err == unix.ENOSYS {
		return errors.Join(ErrAtomicReplaceUnavailable, err)
	}
	return err
}
