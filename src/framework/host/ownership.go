package host

import (
	"fmt"
	"os"
	"path/filepath"
)

// AcquireOwnership locks a host-owned directory until the returned file closes.
func AcquireOwnership(stateDir string) (*os.File, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(stateDir, ".host-lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockOwnership(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("application state is already owned by another host; use a separate --state-dir: %w", err)
	}
	return file, nil
}
