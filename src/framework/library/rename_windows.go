package library

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type fileRenameInformation struct {
	replaceIfExists uint32
	rootDirectory   windows.Handle
	fileNameLength  uint32
	fileName        [256]uint16
}

func renameUnoccupied(source *os.File, from string, destination *os.File, to string) error {
	name, err := windows.NewNTUnicodeString(from)
	if err != nil {
		return err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(source.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.SYNCHRONIZE, &attributes, &status,
		nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(source)
	if err != nil {
		return renameError(err)
	}
	defer windows.CloseHandle(handle)

	target, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	information := fileRenameInformation{rootDirectory: windows.Handle(destination.Fd())}
	if len(target) > len(information.fileName) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	information.fileNameLength = uint32(copy(information.fileName[:], target[:len(target)-1]) * 2)
	err = windows.NtSetInformationFile(handle, &status, (*byte)(unsafe.Pointer(&information)),
		uint32(unsafe.Offsetof(information.fileName))+information.fileNameLength, windows.FileRenameInformation)
	runtime.KeepAlive(destination)
	return renameError(err)
}

func renameError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		if status == windows.STATUS_NOT_SAME_DEVICE {
			return errCrossVolume
		}
		return status.Errno()
	}
	return err
}
