//go:build darwin || linux

package library

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// FileIdentity identifies an object opened by its caller on this host.
func FileIdentity(file *os.File) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	identity, ok := capturedFileIdentity(info)
	if !ok {
		return "", ErrUndoChanged
	}
	return identity, nil
}

func capturedFileIdentity(info fs.FileInfo) (string, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), true
}
