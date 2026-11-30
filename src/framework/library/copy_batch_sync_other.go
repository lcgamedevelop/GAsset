//go:build !darwin

package library

import "os"

func syncStagedFiles(_ []*os.File) (bool, error) { return false, nil }
