package thumbnails

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sourceChangeTime(file *os.File, _ os.FileInfo) (int64, error) {
	// FILE_BASIC_INFO from GetFileInformationByHandleEx.
	var info struct {
		creation, access, write, change int64
		attributes, padding             uint32
	}
	err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return info.change, err
}
