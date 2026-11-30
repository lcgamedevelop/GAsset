package library

import (
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func recoveryMountIdentity(file *os.File) (string, error) {
	var info unix.Statx_t
	if err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &info); err != nil {
		return "", err
	}
	if info.Mask&unix.STATX_MNT_ID == 0 {
		return "", errors.New("cannot identify the recovery filesystem mount")
	}
	return strconv.FormatUint(info.Mnt_id, 10), nil
}
