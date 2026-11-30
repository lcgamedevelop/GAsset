//go:build !linux && !darwin

package library

import "os"

func syncFileChangeStamp(os.FileInfo) string { return "" }
