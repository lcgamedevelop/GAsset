package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoveryCopyBatchReleasesSyncWaitersOnFileFailure(t *testing.T) {
	sourcePath := t.TempDir()
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	destination, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()
	for i := range 20 {
		writeUndoFixture(t, filepath.Join(sourcePath, fmt.Sprintf("%02d.txt", i)), "asset")
	}
	items, err := captureUndoItems(t.Context(), source, ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Remove("10.txt"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- copyRecoveryFiles(ctx, source, ".", destination, ".", items) }()
	select {
	case err := <-result:
		if !errors.Is(err, ErrSourceRevision) {
			t.Fatalf("copy should reject the missing source: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("failed worker did not release the sync waiters")
	}
}
