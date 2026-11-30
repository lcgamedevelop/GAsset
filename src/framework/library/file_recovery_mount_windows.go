package library

import (
	"os"
	"strconv"

	"golang.org/x/sys/windows"
)

func recoveryMountIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return strconv.FormatUint(uint64(info.VolumeSerialNumber), 10), nil
}
