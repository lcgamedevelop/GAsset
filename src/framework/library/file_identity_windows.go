package library

import (
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

// FileIdentity identifies an object opened by its caller on this host.
func FileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

func capturedFileIdentity(fs.FileInfo) (string, bool) {
	// A Go FileInfo does not expose the Win32 volume and file index.
	return "", false
}
