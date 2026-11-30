package remote

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credentialGeneric      = 1
	credentialLocalMachine = 2
)

var (
	credDLL    = windows.NewLazySystemDLL("advapi32.dll")
	credWrite  = credDLL.NewProc("CredWriteW")
	credRead   = credDLL.NewProc("CredReadW")
	credDelete = credDLL.NewProc("CredDeleteW")
	credFree   = credDLL.NewProc("CredFree")
)

type credential struct {
	flags, kind     uint32
	target, comment *uint16
	written         windows.Filetime
	size            uint32
	data            *byte
	persist, count  uint32
	attributes      uintptr
	alias, user     *uint16
}

func credentialTarget(reference string) (*uint16, error) {
	return windows.UTF16PtrFromString("GAsset/MCP/" + reference)
}

func putCredential(reference, value string) error {
	target, err := credentialTarget(reference)
	if err != nil || !validConnectionKey(value) {
		return errors.New("invalid remote credential")
	}
	body := []byte(value)
	item := credential{kind: credentialGeneric, target: target, size: uint32(len(body)),
		data: &body[0], persist: credentialLocalMachine}
	ok, _, _ := credWrite.Call(uintptr(unsafe.Pointer(&item)), 0)
	runtime.KeepAlive(item)
	if ok == 0 {
		return errors.New("could not save the remote key in Windows Credential Manager")
	}
	return nil
}

func getCredential(reference string) (string, error) {
	target, err := credentialTarget(reference)
	if err != nil {
		return "", err
	}
	var item *credential
	ok, _, _ := credRead.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0, uintptr(unsafe.Pointer(&item)))
	if ok == 0 {
		return "", errors.New("could not read the remote key from Windows Credential Manager")
	}
	defer credFree.Call(uintptr(unsafe.Pointer(item)))
	if item == nil || item.size < 24 || item.size > 256 || item.data == nil {
		return "", errors.New("invalid remote credential in Windows Credential Manager")
	}
	return string(unsafe.Slice(item.data, int(item.size))), nil
}

func removeCredential(reference string) error {
	target, err := credentialTarget(reference)
	if err != nil {
		return err
	}
	ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0)
	if ok == 0 && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		return errors.New("could not remove the remote key from Windows Credential Manager")
	}
	return nil
}
