package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateFileContextKeepsConcurrentDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	err := CreateFileContext(t.Context(), path, func(stage *os.File) error {
		if _, err := stage.WriteString("imported"); err != nil {
			return err
		}
		return os.WriteFile(path, []byte("current"), 0o600)
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("publish to a destination created during staging: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "current" {
		t.Fatalf("the file created by the other writer was lost: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary stage was left behind: %v", err)
	}
}
