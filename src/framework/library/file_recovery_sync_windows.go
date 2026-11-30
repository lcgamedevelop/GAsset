package library

import "os"

// Windows has no directory FlushFileBuffers equivalent for ordinary handles.
// The manifest is flushed before rename. Check the directory handle for errors.
func syncRecoveryDirectory(root *os.Root) error {
	_, err := root.Stat(".")
	return err
}
