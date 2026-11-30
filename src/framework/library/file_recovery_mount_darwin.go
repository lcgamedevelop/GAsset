package library

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func recoveryMountIdentity(file *os.File) (string, error) {
	var info unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprint(info.Fsid), nil
}
