package library

import "os"

// Replacing without a reversible exchange can discard a concurrent occupant.
func exchangeReplaceNames(_ *os.File, _ string, _ *os.File, _ string) error {
	return ErrAtomicReplaceUnavailable
}
