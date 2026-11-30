package library

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestImportExternalDirectoryUndoSurvivesRestart(t *testing.T) {
	targetRoot, state := undoFixtureRoot(t), t.TempDir()
	targetSession := recoverySession(t, "external-import-history", targetRoot)
	outside := filepath.Join(undoFixtureRoot(t).Path, "outside-tree")
	if err := os.MkdirAll(filepath.Join(outside, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	asset := filepath.Join(outside, "asset.bin")
	writeUndoFixture(t, asset, "original binary\x00\xff")
	stamp := time.Unix(1755522411, 123456700)
	if err := os.Chtimes(asset, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(asset)
	if err != nil {
		t.Fatal(err)
	}
	target, err := targetSession.CaptureImportTarget(t.Context(), ViewState{RootID: targetRoot.ID}, Entry{})
	if err != nil {
		t.Fatal(err)
	}
	source, err := CaptureImportSource(outside)
	if err != nil {
		t.Fatal(err)
	}
	files := NewFiles(state)
	copied, err := files.Import(t.Context(), source, target, false)
	if err != nil || copied.OperationID == "" || copied.UndoToken != copied.OperationID {
		t.Fatalf("external directory had no durable receipt: %+v, %v", copied, err)
	}
	assertRecoveryBytes(t, asset, "original binary\x00\xff")
	if err := os.RemoveAll(outside); err != nil {
		t.Fatal(err)
	}
	targetSession.cancel()
	targetSession = recoverySession(t, "external-import-history", targetRoot)
	files = NewFiles(state)
	assertImportedCopyHistory(t, files, targetSession, copied.OperationID, targetRoot.ID, "outside-tree")
	inverse, err := files.Undo(t.Context(), targetSession, copied.UndoToken)
	if err != nil || inverse.OperationID == "" || inverse.OperationID == copied.OperationID {
		t.Fatalf("external copy did not undo independently of the original: %+v, %v", inverse, err)
	}
	if _, err := os.Lstat(copied.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external copy remains after undo: %v", err)
	}
	restored, err := files.Undo(t.Context(), targetSession, inverse.UndoToken)
	if err != nil || restored.Path != copied.Path || restored.OperationID == "" {
		t.Fatalf("restore failed: %+v, %v", restored, err)
	}
	path := filepath.Join(copied.Path, "asset.bin")
	assertRecoveryBytes(t, path, "original binary\x00\xff")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != original.Mode().Perm() || !info.ModTime().Equal(original.ModTime()) {
		t.Fatalf("imported file attributes changed: %v, %v", info, err)
	}
	if children, err := os.ReadDir(filepath.Join(copied.Path, "empty")); err != nil || len(children) != 0 {
		t.Fatalf("imported empty directory did not restore: %v, %v", children, err)
	}
}

func TestImportCrossWorkspaceHistoryIsDestinationScoped(t *testing.T) {
	for _, separateVolume := range []bool{false, true} {
		name := "same-volume"
		if separateVolume {
			name = "cross-volume"
		}
		t.Run(name, func(t *testing.T) {
			state := t.TempDir()
			sourceRoot, targetRoot := undoFixtureRoot(t), undoFixtureRoot(t)
			if separateVolume {
				targetRoot = crossVolumeTestRoot(t, state)
			}
			sourceSession := recoverySession(t, "foreign-source", sourceRoot)
			targetSession := recoverySession(t, "copy-destination", targetRoot)
			foreignName := "shared.txt"
			foreignPath := filepath.Join(sourceRoot.Path, foreignName)
			writeUndoFixture(t, foreignPath, "copied snapshot")
			catalog, err := OpenCatalog(t.Context(), filepath.Join(state, "foreign-index.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer catalog.Close()
			sourceSession.Catalog = catalog
			if err := catalog.Scan(t.Context(), sourceRoot, ".", nil); err != nil {
				t.Fatal(err)
			}
			entries, err := catalog.List(t.Context(), Query{RootID: sourceRoot.ID, Directory: "."})
			if err != nil || len(entries) != 1 {
				t.Fatalf("foreign fixture was not indexed: %v, %v", entries, err)
			}
			source, err := sourceSession.CaptureIndexedImportSource(t.Context(), entries[0])
			if err != nil {
				t.Fatal(err)
			}
			target, err := targetSession.CaptureImportTarget(t.Context(), ViewState{RootID: targetRoot.ID}, Entry{})
			if err != nil {
				t.Fatal(err)
			}
			files := NewFiles(state)
			if _, err := files.PasteSelection(t.Context(), source, target, Move, false); err == nil {
				t.Fatal("foreign Cut was accepted")
			}
			writeUndoFixture(t, filepath.Join(targetRoot.Path, foreignName), "occupied")
			if _, err := files.PasteSelection(t.Context(), source, target, Copy, false); !errors.Is(err, ErrConflict) {
				t.Fatalf("foreign copy ignored an occupied destination: %v", err)
			}
			copied, err := files.PasteSelection(t.Context(), source, target, Copy, true)
			if err != nil || copied.OperationID == "" || filepath.Base(copied.Path) != "shared (2).txt" {
				t.Fatalf("foreign copy did not have a durable Keep Both receipt: %+v, %v", copied, err)
			}
			page, err := files.OperationReceipt(t.Context(), sourceSession, copied.OperationID, false)
			if err != nil || len(page.Items) != 0 {
				t.Fatalf("receipt leaked to the source workspace: %+v, %v", page, err)
			}
			if _, err := files.Undo(t.Context(), sourceSession, copied.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
				t.Fatalf("source scope accepted destination undo: %v", err)
			}
			workspace, err := files.openRecovery(targetSession, false)
			if err != nil {
				t.Fatal(err)
			}
			data, err := workspace.ReadFile(string(copied.OperationID) + ".json")
			workspace.Close()
			if err != nil || strings.Contains(string(data), sourceRoot.Path) ||
				strings.Contains(string(data), sourceRoot.ID) || strings.Contains(string(data), sourceSession.Workspace.ID) {
				t.Fatalf("destination manifest exposed the source scope: %s, %v", data, err)
			}
			sourceSession.cancel()
			targetSession.cancel()
			writeUndoFixture(t, foreignPath, "source subsequently changed")
			targetSession = recoverySession(t, "copy-destination", targetRoot)
			files = NewFiles(state)
			assertImportedCopyHistory(t, files, targetSession, copied.OperationID, targetRoot.ID, "shared (2).txt")
			inverse, err := files.Undo(t.Context(), targetSession, copied.UndoToken)
			if err != nil || inverse.OperationID == "" {
				t.Fatalf("foreign copy could not be undone after reopen: %+v, %v", inverse, err)
			}
			assertRecoveryBytes(t, foreignPath, "source subsequently changed")
			assertRecoveryBytes(t, filepath.Join(targetRoot.Path, foreignName), "occupied")
			restored, err := files.Undo(t.Context(), targetSession, inverse.UndoToken)
			if err != nil || restored.Path != copied.Path {
				t.Fatalf("foreign copy did not restore: %+v, %v", restored, err)
			}
			assertRecoveryBytes(t, restored.Path, "copied snapshot")
		})
	}
}

func assertImportedCopyHistory(t *testing.T, files *Files, session *Session, id UndoToken, root, path string) {
	t.Helper()
	page, err := files.OperationReceipt(t.Context(), session, id, true)
	if err != nil || len(page.Items) != 1 || page.Items[0].Action != Copy ||
		page.Items[0].ID != id || page.Items[0].UndoToken != id ||
		page.Items[0].RootID != root || page.Items[0].Path != path ||
		page.Items[0].SourceRootID != "" || page.Items[0].SourcePath != "" {
		t.Fatalf("unexpected import history: %+v, %v", page, err)
	}
}

func TestImportExternalPublishedBeforeReceiptCanUndo(t *testing.T) {
	targetRoot, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "import-interruption", targetRoot)
	files := NewFiles(state)
	forward := filepath.Join(targetRoot.Path, "copied.txt")
	writeUndoFixture(t, forward, "copied")
	mount, err := openPhysicalMount(targetRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	location, items := watchUndo(t.Context(), targetRoot, mount, "copied.txt")
	output, err := location.operationLocation()
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proofForOperation(mount, "copied.txt", items)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := files.openRecovery(session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	id := UndoToken(operationPrefix + rand.Text())
	record := operationRecord{Version: 1, ID: id, Workspace: session.Workspace.ID, Action: Copy, Created: time.Now().UnixNano(),
		Output: output, Result: proof, ExternalSource: true}
	if err := writeOperationRecord(t.Context(), workspace, record, false); err != nil {
		t.Fatal(err)
	}
	session.cancel()
	session = recoverySession(t, "import-interruption", targetRoot)
	files = NewFiles(state)
	assertImportedCopyHistory(t, files, session, id, targetRoot.ID, "copied.txt")
	inverse, err := files.Undo(t.Context(), session, id)
	if err != nil || inverse.OperationID == "" {
		t.Fatalf("interrupted external publication could not be undone: %+v, %v", inverse, err)
	}
	if _, err := os.Stat(forward); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted copy remains after undo: %v", err)
	}
}
