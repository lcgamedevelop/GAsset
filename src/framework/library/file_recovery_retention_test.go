package library

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type retentionFixture struct {
	files       *Files
	session     *Session
	root        Root
	location    operationLocation
	proof       operationProof
	operationID UndoToken
	token       UndoToken
}

func newRetentionFixture(t *testing.T, state string, root Root) retentionFixture {
	t.Helper()
	const path = "output.txt"
	writeUndoFixture(t, filepath.Join(root.Path, path), "retained output")
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	undo, err := captureUndoLocation(root, mount, path)
	if err != nil {
		t.Fatal(err)
	}
	location, err := undo.operationLocation()
	if err != nil {
		t.Fatal(err)
	}
	items, err := captureUndoItems(t.Context(), mount, path)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proofForOperation(mount, path, items)
	if err != nil {
		t.Fatal(err)
	}
	return retentionFixture{
		files: NewFiles(state), session: recoverySession(t, "retention", root), root: root,
		location: location, proof: proof,
		operationID: UndoToken(operationPrefix + rand.Text()), token: UndoToken(recoveryPrefix + rand.Text()),
	}
}

func (fixture retentionFixture) start(t *testing.T) (*os.Root, *os.Root, string, recoveryRecord) {
	t.Helper()
	f := fixture.files
	workspace, err := f.openRecovery(fixture.session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	if err := workspace.Mkdir(string(fixture.token), 0o700); err != nil {
		t.Fatal(err)
	}
	slot, _, err := openRecoveryDirectory(workspace, string(fixture.token))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slot.Close() })
	parent, name, err := fixture.location.open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Close() })
	record, err := f.prepareRetainedOutput(t.Context(), fixture.session, workspace, slot, parent, name,
		fixture.operationID, fixture.token, fixture.location, fixture.proof)
	if err != nil {
		t.Fatal(err)
	}
	return slot, parent, name, record
}

func (fixture retentionFixture) reopen(t *testing.T) retentionFixture {
	t.Helper()
	fixture.session.cancel()
	fixture.session = recoverySession(t, "retention", fixture.root)
	fixture.files = NewFiles(fixture.files.recoveryStateDir)
	return fixture
}

func (fixture retentionFixture) requirePending(t *testing.T) {
	t.Helper()
	if _, err := fixture.files.readRetainedOperation(fixture.session, fixture.operationID,
		fixture.token, fixture.location); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("pending retention was published: %v", err)
	}
	if _, err := fixture.files.LastRecovery(t.Context(), fixture.session); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("pending retention was visible in recovery: %v", err)
	}
	if _, err := fixture.files.Undo(t.Context(), fixture.session, fixture.token); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("pending retention could be restored: %v", err)
	}
}

func (fixture retentionFixture) requireReplayAndRestore(t *testing.T) {
	t.Helper()
	first, err := fixture.files.retainOperationOutput(t.Context(), fixture.session, fixture.operationID,
		fixture.token, fixture.location, fixture.proof)
	if err != nil || first != (Receipt{Action: Delete, Path: fixture.location.absolutePath(), UndoToken: fixture.token}) {
		t.Fatalf("retention did not publish the reserved receipt: %+v %v", first, err)
	}
	if _, err := os.Lstat(first.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("retained output remains live: %v", err)
	}
	fixture = fixture.reopen(t)
	if _, err := fixture.files.Undo(t.Context(), fixture.session, fixture.token); err != nil {
		t.Fatal(err)
	}
	record, err := fixture.files.readRetainedOperation(fixture.session, fixture.operationID, fixture.token, fixture.location)
	if err != nil || record.RetainedAt == 0 || record.RestoredAt < record.RetainedAt {
		t.Fatalf("retention did not remember restoration: %+v %v", record, err)
	}
	for range 2 {
		replayed, err := fixture.files.retainOperationOutput(t.Context(), fixture.session, fixture.operationID,
			fixture.token, fixture.location, fixture.proof)
		if err != nil || replayed != first {
			t.Fatalf("retention replay changed receipt: %+v %v", replayed, err)
		}
	}
	assertRecoveryBytes(t, first.Path, "retained output")
	foreign := recoverySession(t, "foreign-retention", fixture.root)
	if _, err := fixture.files.readRetainedOperation(foreign, fixture.operationID,
		fixture.token, fixture.location); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("foreign scope could read retention: %v", err)
	}
}

func TestLinkedFileRecoveryReplaysAfterSameVolumePublication(t *testing.T) {
	for _, step := range []string{"fresh", "draft", "published"} {
		t.Run(step, func(t *testing.T) {
			fixture := newRetentionFixture(t, t.TempDir(), undoFixtureRoot(t))
			if step != "fresh" {
				slot, parent, name, _ := fixture.start(t)
				if step == "published" {
					if err := moveUnoccupied(parent, name, slot, recoveryAsset); err != nil {
						t.Fatal(err)
					}
				}
				fixture = fixture.reopen(t)
				fixture.requirePending(t)
			}
			fixture.requireReplayAndRestore(t)
		})
	}
}

func TestLinkedFileRecoveryReplaysAcrossVolumes(t *testing.T) {
	for _, step := range []string{"fresh", "verified candidate", "published candidate", "retired source", "changed retired source"} {
		t.Run(step, func(t *testing.T) {
			state := t.TempDir()
			fixture := newRetentionFixture(t, state, crossVolumeTestRoot(t, state))
			if step != "fresh" {
				slot, parent, name, record := fixture.start(t)
				items, err := fixture.proof.verifiedItems(t.Context(), parent, name)
				if err != nil {
					t.Fatal(err)
				}
				record.Cross = &recoveryCrossVolume{OriginalIdentity: record.AssetIdentity, SourceStageNonce: rand.Text()}
				record.AssetIdentity, err = stageRecoveryCopy(t.Context(), parent, name, slot, record.retentionCandidate(), items)
				if err != nil {
					t.Fatal(err)
				}
				stage, identity, err := newRecoveryStage(parent, record.sourceStage())
				if err != nil {
					t.Fatal(err)
				}
				defer stage.Close()
				record.Cross.SourceStageIdentity = identity
				if err := writeRecoveryRecord(t.Context(), slot, record, true); err != nil {
					t.Fatal(err)
				}
				if step != "verified candidate" {
					if err := record.publishRetentionCandidate(t.Context(), slot); err != nil {
						t.Fatal(err)
					}
				}
				if step == "retired source" || step == "changed retired source" {
					if err := moveUnoccupied(parent, name, stage, recoveryAsset); err != nil {
						t.Fatal(err)
					}
				}
				fixture = fixture.reopen(t)
				fixture.requirePending(t)
				if step == "changed retired source" {
					stagedPath := filepath.Join(fixture.root.Path, record.sourceStage(), recoveryAsset)
					writeUndoFixture(t, stagedPath, "concurrent edit")
					_, err := fixture.files.retainOperationOutput(t.Context(), fixture.session, fixture.operationID,
						fixture.token, fixture.location, fixture.proof)
					if !errors.Is(err, ErrUndoChanged) {
						t.Fatalf("changed staged asset was accepted: %v", err)
					}
					assertRecoveryBytes(t, stagedPath, "concurrent edit")
					assertRecoveryBytes(t, filepath.Join(fixture.files.recoveryStateDir, recoveryStore,
						fixture.session.Workspace.ID, string(fixture.token), recoveryAsset), "retained output")
					fixture.requirePending(t)
					return
				}
			}
			fixture.requireReplayAndRestore(t)
		})
	}
}

func TestLinkedFileRecoveryPreservesCopyAndSourceOnCandidateChange(t *testing.T) {
	state := t.TempDir()
	fixture := newRetentionFixture(t, state, crossVolumeTestRoot(t, state))
	slot, parent, name, record := fixture.start(t)
	items, err := fixture.proof.verifiedItems(t.Context(), parent, name)
	if err != nil {
		t.Fatal(err)
	}
	record.Cross = &recoveryCrossVolume{OriginalIdentity: record.AssetIdentity, SourceStageNonce: rand.Text()}
	record.AssetIdentity, err = stageRecoveryCopy(t.Context(), parent, name, slot, record.retentionCandidate(), items)
	if err != nil {
		t.Fatal(err)
	}
	stage, identity, err := newRecoveryStage(parent, record.sourceStage())
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	record.Cross.SourceStageIdentity = identity
	if err := writeRecoveryRecord(t.Context(), slot, record, true); err != nil {
		t.Fatal(err)
	}
	if err := record.publishRetentionCandidate(t.Context(), slot); err != nil {
		t.Fatal(err)
	}
	if err := moveUnoccupied(parent, name, stage, recoveryAsset); err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(slot.Name(), recoveryAsset)
	writeUndoFixture(t, changed, "candidate changed after retirement")
	if _, err := record.finishCrossVolumeRetention(t.Context(), parent, slot, stage, Receipt{}); !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("a changed candidate could authorize source cleanup: %v", err)
	}
	assertRecoveryBytes(t, filepath.Join(stage.Name(), recoveryAsset), "retained output")
	assertRecoveryBytes(t, changed, "candidate changed after retirement")
	fixture.requirePending(t)
}

func TestLinkedFileRecoveryDoesNotAdoptUnregisteredStage(t *testing.T) {
	state := t.TempDir()
	fixture := newRetentionFixture(t, state, crossVolumeTestRoot(t, state))
	slot, parent, _, draft := fixture.start(t)
	draft.Cross = &recoveryCrossVolume{SourceStageNonce: rand.Text()}
	previousCopy := filepath.Join(slot.Name(), draft.retentionCandidate())
	writeUndoFixture(t, previousCopy, "unfinished candidate")
	if err := parent.Mkdir(draft.sourceStage(), 0o700); err != nil {
		t.Fatal(err)
	}
	previousStage := filepath.Join(parent.Name(), draft.sourceStage(), recoveryAsset)
	writeUndoFixture(t, previousStage, "unregistered source stage")
	fixture = fixture.reopen(t)
	fixture.requirePending(t)
	fixture.requireReplayAndRestore(t)
	assertRecoveryBytes(t, previousCopy, "unfinished candidate")
	assertRecoveryBytes(t, previousStage, "unregistered source stage")
}

func TestLinkedFileRecoveryPreservesReplacementAfterPublication(t *testing.T) {
	fixture := newRetentionFixture(t, t.TempDir(), undoFixtureRoot(t))
	slot, parent, name, _ := fixture.start(t)
	if err := moveUnoccupied(parent, name, slot, recoveryAsset); err != nil {
		t.Fatal(err)
	}
	path := fixture.location.absolutePath()
	writeUndoFixture(t, path, "unrelated replacement")
	fixture = fixture.reopen(t)
	_, err := fixture.files.retainOperationOutput(t.Context(), fixture.session, fixture.operationID,
		fixture.token, fixture.location, fixture.proof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.files.Undo(t.Context(), fixture.session, fixture.token); !errors.Is(err, ErrConflict) {
		t.Fatalf("restore accepted an occupied destination: %v", err)
	}
	assertRecoveryBytes(t, path, "unrelated replacement")
}

func TestLinkedFileRecoveryPreservesChangedOutput(t *testing.T) {
	fixture := newRetentionFixture(t, t.TempDir(), undoFixtureRoot(t))
	fixture.start(t)
	writeUndoFixture(t, fixture.location.absolutePath(), "changed output")
	_, err := fixture.files.retainOperationOutput(t.Context(), fixture.session, fixture.operationID,
		fixture.token, fixture.location, fixture.proof)
	if !errors.Is(err, ErrUndoChanged) {
		t.Fatalf("retention accepted changed output: %v", err)
	}
	fixture.requirePending(t)
	assertRecoveryBytes(t, fixture.location.absolutePath(), "changed output")
}
