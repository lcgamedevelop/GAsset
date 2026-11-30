package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func batchedCopyFixture(t *testing.T, root string) string {
	t.Helper()
	const source = "source"
	tree := filepath.Join(root, source)
	for _, part := range []string{"nested/empty", "another/deep/nested"} {
		if err := os.MkdirAll(filepath.Join(tree, filepath.FromSlash(part)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Unix(1755000000, 200000000)
	for index := range 2*copyBatchSize + 3 {
		path := filepath.Join(tree, "nested", fmt.Sprintf("%03d.bin", index))
		writeUndoFixture(t, path, fmt.Sprintf("content %03d\x00", index))
		if err := os.Chmod(path, 0o751); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for _, part := range []string{"another/deep/nested", "nested/empty", "nested", "."} {
		path := filepath.Join(tree, filepath.FromSlash(part))
		if err := os.Chmod(path, 0o751); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	return source
}

func TestBatchedDirectoryCopyAndPastePreserveTree(t *testing.T) {
	root := undoFixtureRoot(t)
	name := batchedCopyFixture(t, root.Path)
	session := recoverySession(t, "batched-copy", root)
	state := t.TempDir()
	files := NewFiles(state)
	copied, err := files.Execute(t.Context(), FileRequest{
		Action: Copy, Session: session, SourceRoot: root, DestinationRoot: root,
		Source: undoFixtureEntry(t, root, name), Name: "copied",
	})
	if err != nil || !validOperationToken(copied.OperationID) || copied.UndoToken != copied.OperationID {
		t.Fatalf("copy = %+v, %v", copied, err)
	}
	source, err := CaptureImportSource(filepath.Join(root.Path, name))
	if err != nil {
		t.Fatal(err)
	}
	target, err := session.CaptureImportTarget(t.Context(), ViewState{RootID: root.ID}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	pasted, err := files.PasteSelection(t.Context(), source, target, Copy, true)
	if err != nil || pasted.Path != filepath.Join(root.Path, "source (2)") ||
		!validOperationToken(pasted.OperationID) || pasted.UndoToken != pasted.OperationID {
		t.Fatalf("paste = %+v, %v", pasted, err)
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	original, err := captureUndoItems(t.Context(), mount, name)
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewFiles(state)
	for _, receipt := range []Receipt{copied, pasted} {
		result, err := captureUndoItems(t.Context(), mount, filepath.Base(receipt.Path))
		if err != nil || recoveryDigest(result) != recoveryDigest(original) {
			t.Fatalf("lost bytes, permission bits, directory members or time stamps in %s: %v", receipt.Path, err)
		}
		if _, err := reopened.Undo(t.Context(), session, receipt.UndoToken); err != nil {
			t.Fatalf("undo %s after reopening the file service: %v", receipt.Path, err)
		}
		if _, err := os.Lstat(receipt.Path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("undo left %s in place: %v", receipt.Path, err)
		}
	}
	if current, err := captureUndoItems(t.Context(), mount, name); err != nil || recoveryDigest(current) != recoveryDigest(original) {
		t.Fatalf("undo modified the source tree: %v", err)
	}
}

func TestBatchedDirectoryCopyRejectsFailureAndCleansStage(t *testing.T) {
	root := undoFixtureRoot(t)
	name := batchedCopyFixture(t, root.Path)
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	if runtime.GOOS != "windows" {
		readOnly := filepath.Join(root.Path, name, "nested")
		if err := os.Chmod(readOnly, 0o550); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(readOnly, 0o750) })
	}
	for _, failure := range []error{ErrConflict, context.Canceled} {
		err := publishCopy(t.Context(), mount, name, mount, "output", true, func(stage string) error {
			info, err := mount.Lstat(filepath.Join(stage, "nested"))
			if err != nil {
				return err
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o550 {
				t.Error("source permissions have not been applied before publication")
			}
			return failure
		})
		if !errors.Is(err, failure) || err.Error() != failure.Error() {
			t.Fatalf("failed copy returned an unexpected cleanup error: %v", err)
		}
		entries, err := os.ReadDir(root.Path)
		if err != nil || len(entries) != 1 || entries[0].Name() != name {
			t.Fatalf("failed copy left a staged or published output: %v, %v", entries, err)
		}
	}
}

func TestCopyBatchCancellationReleasesWorkers(t *testing.T) {
	output, err := os.CreateTemp(t.TempDir(), "staged-")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- copyFileBatch(ctx, []string{"write", "cancel"}, func(ctx context.Context, name string, syncFile stagedFileSync) error {
			if name == "write" {
				close(waiting)
				return errors.Join(syncFile(output), ctx.Err())
			}
			<-waiting
			cancel()
			return fs.ErrPermission
		})
	}()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("copy ignored cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a canceled copy left a worker waiting")
	}
}
