package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func crossVolumeTestRoot(t *testing.T, state string) Root {
	t.Helper()
	base := os.Getenv("GASSET_CROSS_RECOVERY_TEST_VOLUME")
	if base == "" && runtime.GOOS == "linux" {
		base = "/dev/shm"
	}
	if base == "" {
		t.Skip("no isolated second test volume is configured")
	}
	directory, err := os.MkdirTemp(base, "gasset-cross-recovery-")
	if err != nil {
		t.Skipf("a second test volume is unavailable: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	physical, err := filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatal(err)
	}
	probe := "volume-check"
	writeUndoFixture(t, filepath.Join(physical, probe), "probe")
	mount, err := os.OpenRoot(physical)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	dst, err := os.OpenRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := moveUnoccupied(mount, probe, dst, probe); !errors.Is(err, errCrossVolume) {
		t.Skipf("an exclusive move from the test location does not return cross-volume: %v", err)
	}
	if err := mount.Remove(probe); err != nil {
		t.Fatal(err)
	}
	return Root{ID: "isolated-cross-volume", Path: physical}
}

func TestFileRecoveryAcrossVolumes(t *testing.T) {
	state := t.TempDir()
	root := crossVolumeTestRoot(t, state)
	session := recoverySession(t, "cross-volume", root)
	name := "asset"
	tree := filepath.Join(root.Path, name)
	empty := filepath.Join(tree, "nested", "empty")
	if err := os.MkdirAll(empty, 0o750); err != nil {
		t.Fatal(err)
	}
	diskFile := filepath.Join(tree, "nested", "file")
	writeUndoFixture(t, diskFile, "contents\x00")
	stamp := time.Unix(1755522411, 123456700)
	if err := os.Chtimes(diskFile, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(diskFile, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.Stat(diskFile)
	if err != nil {
		t.Fatal(err)
	}
	receipt := deleteFixture(t, NewFiles(state), session, root, name, Delete)
	if _, err := os.Lstat(tree); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source still exists: %v", err)
	}
	saved := filepath.Join(state, recoveryStore, session.Workspace.ID, string(receipt.UndoToken), recoveryAsset)
	assertRecoveryBytes(t, filepath.Join(saved, "nested", "file"), "contents\x00")
	session.cancel()
	reopened := recoverySession(t, "cross-volume", root)
	restarted := NewFiles(state)
	if token, err := restarted.LastRecovery(t.Context(), reopened); err != nil || token != receipt.UndoToken {
		t.Fatalf("latest recovery after restart: %q, %v", token, err)
	}
	writeUndoFixture(t, tree, "occupied")
	if _, err := restarted.Undo(t.Context(), reopened, receipt.UndoToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("occupied original allowed restore: %v", err)
	}
	assertRecoveryBytes(t, tree, "occupied")
	if err := os.Remove(tree); err != nil {
		t.Fatal(err)
	}
	restored, err := restarted.Undo(t.Context(), reopened, receipt.UndoToken)
	if err != nil || !validOperationToken(restored.OperationID) {
		t.Fatal(err)
	}
	assertRecoveryBytes(t, diskFile, "contents\x00")
	if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
		t.Fatalf("empty directory lost or changed: %v, %v", entries, err)
	}
	current, err := os.Stat(diskFile)
	if err != nil || current.Mode() != original.Mode() || !current.ModTime().Equal(original.ModTime()) {
		t.Fatalf("file metadata did not survive: %+v, %v", current, err)
	}
	if replay, err := restarted.Undo(t.Context(), reopened, receipt.UndoToken); err != nil || replay != restored {
		t.Fatalf("consumed restore did not replay its original receipt: %+v %v", replay, err)
	}
	if entries, err := os.ReadDir(root.Path); err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("source volume contains unconsumed stages: %v, %v", entries, err)
	}
}

func TestFileRecoveryCrossVolumeResumesInterruptedPublication(t *testing.T) {
	for _, interrupted := range []string{"delete", "restore", "unjournaled-stage", "incomplete-source-cleanup"} {
		t.Run(interrupted, func(t *testing.T) {
			root, state := undoFixtureRoot(t), t.TempDir()
			session := recoverySession(t, "interrupted", root)
			files := NewFiles(state)
			name := "asset.txt"
			path := filepath.Join(root.Path, name)
			payload := "original!"
			writeUndoFixture(t, path, payload)
			mount, err := os.OpenRoot(root.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer mount.Close()
			parent, identity, err := recoveryParent(mount, name)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			items, err := captureUndoItems(t.Context(), parent, name)
			if err != nil {
				t.Fatal(err)
			}
			sourceID, err := recoveryIdentity(parent, name, items[0].info)
			if err != nil {
				t.Fatal(err)
			}
			workspace, err := files.openRecovery(session, true)
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			token := UndoToken("delete-ABCDEFGHIJKLMNOPQRSTUVWXYZ")
			slot, _, err := newRecoveryStage(workspace, string(token))
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			backupID, err := stageRecoveryCopy(t.Context(), parent, name, slot, recoveryAsset, items)
			if err != nil {
				t.Fatal(err)
			}
			record := recoveryRecord{Version: recoveryVersion, Token: token, WorkspaceID: session.Workspace.ID,
				Created: time.Now().UnixNano(), Root: root, Relative: name, MountIdentity: identity.mount,
				ParentIdentity: identity.parent, AssetIdentity: backupID, Digest: recoveryDigest(items)}
			record.Cross = &recoveryCrossVolume{OriginalIdentity: sourceID}
			stage, stageID, err := newRecoveryStage(parent, record.sourceStage())
			if err != nil {
				t.Fatal(err)
			}
			record.Cross.SourceStageIdentity = stageID
			defer stage.Close()
			if err := writeRecoveryRecord(t.Context(), slot, record, false); err != nil {
				t.Fatal(err)
			}
			if _, err := files.LastRecovery(t.Context(), session); !errors.Is(err, ErrUndoUnavailable) {
				t.Fatalf("unpublished delete exposed recovery: %v", err)
			}
			assertRecoveryBytes(t, path, payload)
			if err := moveUnoccupied(parent, name, stage, recoveryAsset); err != nil {
				t.Fatal(err)
			}
			switch interrupted {
			case "restore":
				publishInterruptedRecovery(t, parent, slot, name, record)
			case "unjournaled-stage":
				orphan := filepath.Join(root.Path, record.restoreStage())
				if err := os.Mkdir(orphan, 0o700); err != nil {
					t.Fatal(err)
				}
				writeUndoFixture(t, filepath.Join(orphan, "other.txt"), "unknown stage content")
			case "incomplete-source-cleanup":
				record.Cross.SourceRetired = true
				if err := writeRecoveryRecord(t.Context(), slot, record, true); err != nil {
					t.Fatal(err)
				}
				writeUndoFixture(t, filepath.Join(root.Path, record.sourceStage(), recoveryAsset), "changed stage remainder")
			}
			session.cancel()
			session = recoverySession(t, "interrupted", root)
			files = NewFiles(state)
			if got, err := files.LastRecovery(t.Context(), session); err != nil || got != token {
				t.Fatalf("missed recoverable staged source: %q, %v", got, err)
			}
			receipt, err := files.Undo(t.Context(), session, token)
			if interrupted == "incomplete-source-cleanup" {
				if receipt.Path != path || !errors.Is(err, ErrUndoChanged) {
					t.Fatalf("published restore lost its cleanup diagnostic: %+v, %v", receipt, err)
				}
				assertRecoveryBytes(t, filepath.Join(root.Path, record.sourceStage(), recoveryAsset), "changed stage remainder")
			} else if err != nil || receipt.Path != path {
				t.Fatalf("restore could not resume: %+v, %v", receipt, err)
			}
			if interrupted == "unjournaled-stage" {
				assertRecoveryBytes(t, filepath.Join(root.Path, record.restoreStage(), "other.txt"), "unknown stage content")
			}
			assertRecoveryBytes(t, path, payload)
			if _, err := files.LastRecovery(t.Context(), session); !errors.Is(err, ErrUndoUnavailable) {
				t.Fatalf("consumed recovery still listed: %v", err)
			}
			replay, err := files.Undo(t.Context(), session, token)
			if interrupted == "restore" {
				if !errors.Is(err, ErrUndoUnavailable) {
					t.Fatalf("replay invented a receipt for an already-published older restore: %+v %v", replay, err)
				}
			} else if err != nil || replay != receipt || !validOperationToken(replay.OperationID) {
				t.Fatalf("consumed undo did not replay its original restore receipt: %+v %v", replay, err)
			}
		})
	}
}

func publishInterruptedRecovery(t *testing.T, parent, slot *os.Root, name string, record recoveryRecord) {
	t.Helper()
	stage, stageID, err := newRecoveryStage(parent, record.restoreStage())
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	record.Cross.RestoreStageIdentity = stageID
	items, err := captureUndoItems(t.Context(), slot, recoveryAsset)
	if err != nil {
		t.Fatal(err)
	}
	id, err := stageRecoveryCopy(t.Context(), slot, recoveryAsset, stage, recoveryAsset, items)
	if err != nil {
		t.Fatal(err)
	}
	record.Cross.RestoredIdentity = id
	if err := writeRecoveryRecord(t.Context(), slot, record, true); err != nil {
		t.Fatal(err)
	}
	if err := moveUnoccupied(stage, recoveryAsset, parent, name); err != nil {
		t.Fatal(err)
	}
	if err := context.Cause(t.Context()); err != nil {
		t.Fatal(err)
	}
}
