//go:build linux || darwin

package host

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockOwnership(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
