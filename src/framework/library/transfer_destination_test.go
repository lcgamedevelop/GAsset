package library

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTransferDestinationAndLargeDirectoryPreflight(t *testing.T) {
	dir := t.TempDir()
	source, err := os.Create(filepath.Join(dir, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Truncate(TransferTreeMaxBytes + 1); err != nil {
		_ = source.Close()
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	captured, err := CaptureImportSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fits, err := captured.FitsTransferArchive(t.Context()); err != nil || fits {
		t.Fatalf("oversized directory budget: %t (%v)", fits, err)
	}
	destination, err := OpenTransferDestination(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()
	rootID, err := destination.StableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	sceneID, err := destination.CreateDirectory(t.Context(), "scenes", rootID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := destination.CreateFile(t.Context(), "../outside", rootID, false, func(*os.File) error { return nil }); err == nil {
		t.Fatal("accepted a path outside the selected folder")
	}
	write := func(file *os.File) error {
		_, err := io.WriteString(file, "scene")
		return err
	}
	if _, err := destination.CreateFile(t.Context(), "scenes/current", sceneID, false, write); err != nil {
		t.Fatal(err)
	}
	if _, err := destination.CreateFile(t.Context(), "scenes/current", sceneID, false, write); err == nil {
		t.Fatal("replaced the existing destination")
	}
	if result, err := destination.CreateFile(t.Context(), "scenes/current", sceneID, true, write); err != nil || result == "scenes/current" {
		t.Fatalf("keep both: %q (%v)", result, err)
	}
	newContent := bytes.Repeat([]byte{0, 255, 15, 8}, 70<<10)
	writeUpdated := func(file *os.File) error {
		_, err := file.Write(newContent)
		return err
	}
	if _, err := destination.ReplaceFile(t.Context(), "scenes/current", sceneID,
		replaceBodyDigest([]byte("older")), replaceBodyDigest(newContent), writeUpdated); !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("allowed stale replacement: %v", err)
	}
	if saved, err := destination.ReplaceFile(t.Context(), "scenes/current", sceneID,
		replaceBodyDigest([]byte("scene")), replaceBodyDigest(newContent), writeUpdated); err != nil || saved != "scenes/current" {
		t.Fatalf("guarded binary replacement: %q (%v)", saved, err)
	}
	actual, err := os.ReadFile(filepath.Join(dir, "scenes", "current"))
	if err != nil || !bytes.Equal(actual, newContent) {
		t.Fatalf("replacement did not preserve the planned bytes: %v", err)
	}
	if err := os.Rename(filepath.Join(dir, "scenes"), filepath.Join(dir, "former-scenes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "scenes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := destination.CreateFile(t.Context(), "scenes/new", sceneID, false, write); !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("write into a replacement directory: %v", err)
	}
	if _, err := destination.CreateDirectory(t.Context(), "scenes/new", sceneID); !errors.Is(err, ErrSourceRevision) {
		t.Fatalf("mkdir in a replacement directory: %v", err)
	}
}

func TestSyncBaselineRetainsVerifiedArchiveMembers(t *testing.T) {
	state, mount := t.TempDir(), t.TempDir()
	tree := filepath.Join(mount, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "branch"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := []byte{0, 17, 252}
	if err := os.WriteFile(filepath.Join(tree, "branch", "asset.bin"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := CaptureImportSource(tree)
	if err != nil {
		t.Fatal(err)
	}
	proofs := make(map[string]string)
	withMembers, err := source.FingerprintTransferTree(t.Context(), func(name, digest string) {
		proofs[name] = digest
	})
	if err != nil || len(proofs) != 1 || proofs["branch/asset.bin"] != replaceBodyDigest(body) {
		t.Fatalf("archive file proofs: %+v (%v)", proofs, err)
	}
	withoutMembers, err := source.FingerprintTransfer(t.Context(), nil)
	if err != nil || withoutMembers != withMembers {
		t.Fatalf("file proofs changed the directory fingerprint: %+v (%v)", withoutMembers, err)
	}
	workspace := Workspace{ID: "transfer-fixture", Roots: []Root{{ID: "mount", Path: mount}}}
	session, err := OpenSession(t.Context(), state, workspace, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseline := NewSyncBaseline(session, "upload", "account-a", "mount")
	if err := errors.Join(baseline.Record(t.Context(), proofs), session.Close()); err != nil {
		t.Fatal(err)
	}
	session, err = OpenSession(t.Context(), state, workspace, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	baseline = NewSyncBaseline(session, "upload", "account-a", "mount")
	if got, err := baseline.Lookup(t.Context(), "branch/asset.bin"); err != nil || got != replaceBodyDigest(body) {
		t.Fatalf("reopened baseline: %q (%v)", got, err)
	}
	other := NewSyncBaseline(session, "upload", "account-b", "mount")
	if got, err := other.Lookup(t.Context(), "branch/asset.bin"); err != nil || got != "" {
		t.Fatalf("baseline was visible to another endpoint: %q (%v)", got, err)
	}
}

func TestTransferReplacementUndoRecoversPublishedDraft(t *testing.T) {
	fixture := newSourceEditFixture(t)
	ctx := t.Context()
	mount, err := openPhysicalMount(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	output, ids, err := recoveryParent(mount, filepath.FromSlash(editRelative))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	name := filepath.Base(editRelative)
	before := replaceBodyDigest([]byte(editBefore))
	content := []byte{0, 117, 252}
	after := replaceBodyDigest(content)
	stage, err := stageTransferReplacement(ctx, output, name, before, after, func(file *os.File) error {
		_, err := file.Write(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.root.Close()
	workspace, err := fixture.files.openRecovery(fixture.session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	id := keyedOperationID("transfer-replace-v1", fixture.session.Workspace.ID, "pending")
	if err := writeReplaceSidecar(ctx, workspace, id, output, name, stage.before); err != nil {
		t.Fatal(err)
	}
	record := operationRecord{Version: 1, ID: id, Workspace: fixture.session.Workspace.ID, Action: Replace,
		Created: time.Now().UnixNano(), Result: stage.after.proof,
		Output:  operationLocation{Root: fixture.root, Relative: editRelative, Mount: ids.mount, Parent: ids.parent},
		Replace: &replaceUndoData{PreviousDigest: before},
		Edit: &sourceEditData{Before: stage.before.proof, AfterRevision: stage.after.proof.Digest,
			RequestDigest: replaceBodyDigest([]byte("pending")), InputDigest: replaceBodyDigest([]byte(before + after)),
			Stage: stage.name, StageIdentity: stage.id, Transfer: true},
	}
	if err := writeOperationRecord(ctx, workspace, record, false); err != nil {
		t.Fatal(err)
	}
	if published, err := record.editPlacement().publish(ctx, fixture.session, output, stage.root, name); err != nil || !published {
		t.Fatalf("publish before recording its outcome: %t (%v)", published, err)
	}
	if _, err := fixture.files.Undo(ctx, fixture.session, id); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(fixture.path)
	if err != nil || string(actual) != editBefore {
		t.Fatalf("undo did not restore the previous file: %q (%v)", actual, err)
	}
}
