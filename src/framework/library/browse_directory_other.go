//go:build !darwin && !linux

package library

import "os"

func openLinkDirectory(mount *os.Root, name string) (*os.File, error) {
	return mount.Open(name)
}
