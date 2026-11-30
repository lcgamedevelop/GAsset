package host

import (
	"fmt"
	"os"
	"path/filepath"
)

// AcquireOwnership locks a host-owned directory until the returned file closes.
func AcquireOwnership(stateDir string) (*os.File, error) {
	file, err := acquireDirectoryLock(stateDir, true)
	if err != nil {
		return nil, fmt.Errorf("application state could not be locked; use a separate --state-dir: %w", err)
	}
	return file, nil
}

func acquireDirectoryLock(stateDir string, exclusive bool) (*os.File, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(stateDir, ".host-lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockOwnership(file, exclusive); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
