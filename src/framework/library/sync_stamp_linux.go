package library

import (
	"fmt"
	"os"
	"syscall"
)

func syncFileChangeStamp(info os.FileInfo) string {
	if value, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d/%d", value.Ctim.Sec, value.Ctim.Nsec)
	}
	return ""
}
