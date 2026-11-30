package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryPublicationPreservesATargetCreatedWhileStaging(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "Selection")
	err := CreateDirectoryContext(t.Context(), target, func(stage *os.Root) error {
		if err := stage.WriteFile("download.txt", []byte("downloaded content"), 0o600); err != nil {
			return err
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("private stage visible at destination: %v", err)
		}
		if err := os.Mkdir(target, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, "original.txt"), []byte("existing content"), 0o600)
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("publish into an occupied directory: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(target, "original.txt"))
	if err != nil || string(content) != "existing content" {
		t.Fatalf("target changed: %q, %v", content, err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 || entries[0].Name() != "Selection" {
		t.Fatalf("private stage was left behind: %v, %v", entries, err)
	}
}
