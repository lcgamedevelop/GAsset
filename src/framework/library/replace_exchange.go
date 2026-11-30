package library

import (
	"errors"
	"os"
)

// ErrAtomicReplaceUnavailable means the filesystem cannot exchange names
// atomically while retaining the displaced entry for validation or recovery.
var ErrAtomicReplaceUnavailable = errors.New("atomic source replacement is unavailable on this filesystem")

func exchangeReplaceEntries(output *os.Root, name string, stage *os.Root, staged string) error {
	left, err := output.Open(".")
	if err != nil {
		return err
	}
	defer left.Close()
	right, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer right.Close()
	return exchangeReplaceNames(left, name, right, staged)
}
