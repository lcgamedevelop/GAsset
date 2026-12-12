package thumbnails

import (
	"errors"
	"os"
	"syscall"
)

func sourceChangeTime(_ *os.File, info os.FileInfo) (int64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("thumbnail source change time is unavailable")
	}
	return stat.Ctimespec.Nano(), nil
}
