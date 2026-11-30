//go:build darwin

package library

import (
	"os"
	"testing"
)

func TestCopyBatchSyncRequiresOneAPFSDevice(t *testing.T) {
	state := t.TempDir()
	root := crossVolumeTestRoot(t, state)
	create := func(directory string) *os.File {
		t.Helper()
		file, err := os.CreateTemp(directory, "staged-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		if _, err := file.WriteString("staged data"); err != nil {
			t.Fatal(err)
		}
		return file
	}
	first, second := create(root.Path), create(root.Path)
	other := create(state)
	if grouped, err := syncStagedFiles([]*os.File{first, second}); err != nil || !grouped {
		t.Fatalf("staged files on the same APFS device did not share a flush: %t %v", grouped, err)
	}
	if grouped, err := syncStagedFiles([]*os.File{first, other}); err != nil || grouped {
		t.Fatalf("staged files on different devices shared a flush: %t %v", grouped, err)
	}
	if grouped, err := syncStagedFiles([]*os.File{first}); err != nil || grouped {
		t.Fatalf("single-file copy attempted a grouped flush: %t %v", grouped, err)
	}
}
