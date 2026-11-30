package remote

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const credentialService = "com.gasset.remote"

var keychain = sync.OnceValues(func() (keychainAPI, error) {
	handle, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return keychainAPI{}, errors.New("macOS Keychain is unavailable")
	}
	api := keychainAPI{}
	purego.RegisterLibFunc(&api.add, handle, "SecKeychainAddGenericPassword")
	purego.RegisterLibFunc(&api.find, handle, "SecKeychainFindGenericPassword")
	purego.RegisterLibFunc(&api.free, handle, "SecKeychainItemFreeContent")
	purego.RegisterLibFunc(&api.remove, handle, "SecKeychainItemDelete")
	core, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return keychainAPI{}, errors.New("macOS Core Foundation is unavailable")
	}
	purego.RegisterLibFunc(&api.release, core, "CFRelease")
	return api, nil
})

type keychainAPI struct {
	add     func(uintptr, uint32, string, uint32, string, uint32, string, *uintptr) int32
	find    func(uintptr, uint32, string, uint32, string, *uint32, *unsafe.Pointer, *uintptr) int32
	free    func(uintptr, unsafe.Pointer) int32
	remove  func(uintptr) int32
	release func(uintptr)
}

func putCredential(reference, value string) error {
	api, err := keychain()
	if err != nil {
		return err
	}
	code := api.add(0, uint32(len(credentialService)), credentialService, uint32(len(reference)), reference,
		uint32(len(value)), value, nil)
	return keychainError(code)
}

func getCredential(reference string) (string, error) {
	api, err := keychain()
	if err != nil {
		return "", err
	}
	var size uint32
	var data unsafe.Pointer
	code := api.find(0, uint32(len(credentialService)), credentialService, uint32(len(reference)), reference, &size, &data, nil)
	if err := keychainError(code); err != nil {
		return "", err
	}
	defer api.free(0, data)
	if size < 24 || size > 256 || data == nil {
		return "", errors.New("invalid remote credential in macOS Keychain")
	}
	return string(unsafe.Slice((*byte)(data), int(size))), nil
}

func removeCredential(reference string) error {
	api, err := keychain()
	if err != nil {
		return err
	}
	var item uintptr
	code := api.find(0, uint32(len(credentialService)), credentialService, uint32(len(reference)), reference, nil, nil, &item)
	const notFound = -25300
	if code == notFound {
		return nil
	}
	if err := keychainError(code); err != nil {
		return err
	}
	defer api.release(item)
	return keychainError(api.remove(item))
}

func keychainError(code int32) error {
	switch code {
	case 0:
		return nil
	case -25300:
		return errors.New("remote credential was not found in macOS Keychain")
	case -25293, -25308, -128:
		return errors.New("macOS Keychain access was declined")
	default:
		return errors.New("macOS Keychain could not complete the remote credential operation")
	}
}
