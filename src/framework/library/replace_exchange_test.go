package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

func requireReplaceExchange(t *testing.T, root Root) {
	t.Helper()
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	const left, right = "test-exchange-left", "test-exchange-right"
	writeUndoFixture(t, filepath.Join(root.Path, left), "left")
	writeUndoFixture(t, filepath.Join(root.Path, right), "right")
	defer mount.Remove(left)
	defer mount.Remove(right)
	if err := exchangeReplaceEntries(mount, left, mount, right); errors.Is(err, ErrAtomicReplaceUnavailable) {
		t.Skip("fixture storage does not support atomic name exchange")
	} else if err != nil {
		t.Fatal(err)
	}
}

func TestAtomicSourceReplacementRemainsReadable(t *testing.T) {
	fixture := newSourceEditFixture(t)
	requireReplaceExchange(t, fixture.root)
	done, finished := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	var reads atomic.Int64
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				result <- nil
				return
			default:
			}
			data, err := os.ReadFile(fixture.path)
			if err != nil {
				result <- err
				return
			}
			if string(data) != editBefore && string(data) != editAfter {
				result <- errors.New("a reader observed partial replacement bytes")
				return
			}
			reads.Add(1)
		}
	}()
	stop := sync.OnceFunc(func() { close(done); <-finished })
	defer stop()
	revision := fixture.initial.Revision
	for trial := range 4 {
		saved := fixture.save(t, revision, editAfter, fmt.Sprintf("atomic visibility %d", trial))
		if _, err := fixture.files.Undo(t.Context(), fixture.session, saved.Receipt.UndoToken); err != nil {
			t.Fatal(err)
		}
		current, err := fixture.root.ReadSourceSnapshot(t.Context(), editRelative, maxReplaceUndoBytes)
		if err != nil {
			t.Fatal(err)
		}
		revision = current.Revision
	}
	stop()
	if err := <-result; err != nil {
		t.Fatalf("the live name became unavailable: %v", err)
	}
	if reads.Load() == 0 {
		t.Fatal("the fixture made no concurrent reads")
	}
}

func TestAtomicSourceReplacementRecoversExchangedNames(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprint("conflict=", conflict), func(t *testing.T) {
			fixture := newSourceEditFixture(t)
			requireReplaceExchange(t, fixture.root)
			workspace, err := fixture.files.openRecovery(fixture.session, true)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			const key = "interrupted after exchange"
			id := sourceEditID(fixture.session, key)
			record, err := fixture.files.prepareWorkspaceEditTarget(t.Context(), fixture.session, workspace,
				sourceEditTarget{root: fixture.root, relative: editRelative}, fixture.initial.Revision,
				[]byte(editAfter), maxReplaceUndoBytes, key, id)
			if err != nil {
				t.Fatal(err)
			}
			output, name, err := record.Output.open()
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			stage, err := openRecoveryStage(output, record.Edit.Stage, record.Edit.StageIdentity)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			if conflict {
				if err := moveUnoccupied(output, name, output, "user-moved-original"); err != nil {
					t.Fatal(err)
				}
				writeUndoFixture(t, fixture.path, "concurrent user occupant")
			}
			if err := exchangeReplaceEntries(output, name, stage, replaceCandidate); err != nil {
				t.Fatal(err)
			}
			assertRecoveryBytes(t, fixture.path, editAfter)
			if _, err := stage.Lstat(replaceBackup); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("fixture did not stop immediately after the name exchange: %v", err)
			}

			fixture = fixture.restart(t)
			if conflict {
				_, err := fixture.files.ReplaceWorkspaceSource(t.Context(), fixture.session, fixture.root,
					editRelative, fixture.initial.Revision, []byte(editAfter), maxReplaceUndoBytes, key)
				if !errors.Is(err, ErrUndoChanged) {
					t.Fatalf("a conflict became a completed save: %v", err)
				}
				assertRecoveryBytes(t, fixture.path, "concurrent user occupant")
				assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceCandidate), editAfter)
				assertRecoveryBytes(t, filepath.Join(fixture.root.Path, "user-moved-original"), editBefore)
				if page, err := fixture.files.OperationReceipt(t.Context(), fixture.session, id, false); err != nil || len(page.Items) != 0 {
					t.Fatalf("a conflict published a receipt: %+v %v", page, err)
				}
				return
			}
			replayed := fixture.save(t, fixture.initial.Revision, editAfter, key)
			if replayed.Receipt.OperationID != id || replayed.Revision != record.Edit.AfterRevision {
				t.Fatal("exchange replay returned a different receipt")
			}
			assertRecoveryBytes(t, fixture.path, editAfter)
			if _, err := output.Lstat(record.Edit.Stage); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("replay left its private stage: %v", err)
			}
		})
	}
}

func TestAtomicReplaceInverseResumesExchangedNames(t *testing.T) {
	fixture := newReplaceUndoFixture(t)
	requireReplaceExchange(t, fixture.record.Output.Root)
	workspace, err := fixture.files.openRecovery(fixture.session, false)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	output, name, err := fixture.record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stage, err := fixture.record.openReplaceStage(t.Context(), workspace, output)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	inverse, err := fixture.record.prepareReplaceInverse(t.Context(), workspace, output, stage, name, []byte(testReplacePrevious))
	if err != nil {
		t.Fatal(err)
	}
	if err := exchangeReplaceEntries(output, name, stage, replaceCandidate); err != nil {
		t.Fatal(err)
	}
	assertRecoveryBytes(t, fixture.path, testReplacePrevious)
	fixture = fixture.restart(t)
	receipt, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID)
	if err != nil || receipt.OperationID != inverse.ID {
		t.Fatalf("undo did not finalize the recorded exchange: %+v %v", receipt, err)
	}
	assertRecoveryBytes(t, fixture.path, testReplacePrevious)
}

func TestUnsupportedExchangePlacementStillUsesDurableReceipt(t *testing.T) {
	fixture := newSourceEditFixture(t)
	workspace, err := fixture.files.openRecovery(fixture.session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	const key = "guarded fallback"
	id := sourceEditID(fixture.session, key)
	record, err := fixture.files.prepareWorkspaceEditTarget(t.Context(), fixture.session, workspace,
		sourceEditTarget{root: fixture.root, relative: editRelative}, fixture.initial.Revision,
		[]byte(editAfter), maxReplaceUndoBytes, key, id)
	if err != nil {
		t.Fatal(err)
	}
	output, name, err := record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stage, err := openRecoveryStage(output, record.Edit.Stage, record.Edit.StageIdentity)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	placed, err := record.editPlacement().publishWithoutExchange(t.Context(), fixture.session, output, stage, name)
	if err != nil || !placed {
		t.Fatalf("guarded fallback did not publish: %v", err)
	}
	assertRecoveryBytes(t, fixture.path, editAfter)
	assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceBackup), editBefore)
	fixture = fixture.restart(t)
	saved := fixture.save(t, fixture.initial.Revision, editAfter, key)
	if saved.Receipt.OperationID != id {
		t.Fatal("guarded fallback did not retain the reserved receipt")
	}
}

func TestUnimplementedReplaceExchangeDoesNotChangeNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the platform provides an exchange backend")
	}
	root := undoFixtureRoot(t)
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	writeUndoFixture(t, filepath.Join(root.Path, "live"), "original")
	writeUndoFixture(t, filepath.Join(root.Path, "candidate"), "new")
	if err := exchangeReplaceEntries(mount, "live", mount, "candidate"); !errors.Is(err, ErrAtomicReplaceUnavailable) {
		t.Fatalf("a platform without exchange did not fail explicitly: %v", err)
	}
	assertRecoveryBytes(t, filepath.Join(root.Path, "live"), "original")
	assertRecoveryBytes(t, filepath.Join(root.Path, "candidate"), "new")
}
