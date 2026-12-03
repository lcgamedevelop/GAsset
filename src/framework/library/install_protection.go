package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
)

var protectedInstallation atomic.Pointer[[]string]

func ProtectInstallation(paths []string) {
	paths = slices.Clone(paths)
	protectedInstallation.Store(&paths)
}

// CheckInstallationWrite keeps workspace mutations and state outside installation-owned files.
func CheckInstallationWrite(path string) error {
	protected := protectedInstallation.Load()
	if protected == nil || len(*protected) == 0 {
		return nil
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	physical, err := resolveWritePath(absolute)
	if err != nil {
		return err
	}
	for _, entry := range *protected {
		if pathWithin(entry, absolute) || pathWithin(absolute, entry) || pathWithin(entry, physical) || pathWithin(physical, entry) {
			return fmt.Errorf("the application installation owns %s", entry)
		}
	}
	return nil
}

func pathWithin(directory, name string) bool {
	relative, err := filepath.Rel(directory, name)
	return err == nil && filepath.IsLocal(relative)
}

func resolveWritePath(absolute string) (string, error) {
	for parent := absolute; ; parent = filepath.Dir(parent) {
		physical, err := filepath.EvalSymlinks(parent)
		if err == nil {
			rest, err := filepath.Rel(parent, absolute)
			return filepath.Join(physical, rest), err
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(parent) == parent {
			return "", err
		}
	}
}
