//go:build darwin || linux

package library

import (
	"errors"
	"os"
)

func syncRecoveryDirectory(root *os.Root) error {
	file, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
