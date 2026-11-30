package library

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceSourceEditRescuesRetiredOriginal(t *testing.T) {
	for _, condition := range []string{"missing", "modified", "occupied"} {
		t.Run(condition, func(t *testing.T) {
			root := undoFixtureRoot(t)
			session := recoverySession(t, "edit-rescue", root)
			mount, err := openPhysicalMount(root)
			if err != nil {
				t.Fatal(err)
			}
			defer mount.Close()
			const name = "source.txt"
			output, identity, err := recoveryParent(mount, name)
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			original := []byte("verified original")
			originalInfo, err := prepareSourceReplacement(output, name, 0o640, original)
			if err != nil {
				t.Fatal(err)
			}
			before, err := replaceOutputProof(output, name, originalInfo, original)
			if err != nil {
				t.Fatal(err)
			}
			stageName := replaceStagePrefix + rand.Text()
			stage, stageID, err := newRecoveryStage(output, stageName)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			replacement := []byte("new text")
			candidate, err := prepareSourceReplacement(stage, replaceCandidate, 0o640, replacement)
			if err != nil {
				t.Fatal(err)
			}
			after, err := replaceOutputProof(stage, replaceCandidate, candidate, replacement)
			if err != nil {
				t.Fatal(err)
			}
			placement := replacePlacement{
				location:  operationLocation{Root: root, Relative: name, Mount: identity.mount, Parent: identity.parent},
				stageName: stageName, stageID: stageID, before: before, after: after, priorDigest: replaceBodyDigest(original),
			}
			if err := moveUnoccupied(output, name, stage, replaceBackup); err != nil {
				t.Fatal(err)
			}
			damaged := filepath.Join(stage.Name(), replaceCandidate)
			live := filepath.Join(root.Path, name)
			if condition == "missing" {
				if err := os.Remove(damaged); err != nil {
					t.Fatal(err)
				}
			} else {
				writeUndoFixture(t, damaged, "externally modified candidate")
			}
			if condition == "occupied" {
				writeUndoFixture(t, live, "later occupant")
			}
			moved, err := placement.publish(t.Context(), session, output, stage, name)
			if moved || !errors.Is(err, ErrUndoChanged) {
				t.Fatalf("damaged replacement was accepted: %t, %v", moved, err)
			}
			if condition == "occupied" {
				assertRecoveryBytes(t, live, "later occupant")
				assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceBackup), string(original))
			} else if err := before.verify(t.Context(), output, name); err != nil {
				t.Fatalf("original was not restored with its proof: %v", err)
			}
			if condition != "missing" {
				assertRecoveryBytes(t, damaged, "externally modified candidate")
			}
		})
	}
}
