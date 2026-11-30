package library

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCrossMoveExecutorRecoversInterruptedPhases(t *testing.T) {
	for _, interrupted := range []string{"placement", "retirement", "cleanup"} {
		t.Run(interrupted, func(t *testing.T) {
			session, workspace, record := prepareCrossMoveFixture(t)
			source, from, err := record.Source.open()
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			target, to, err := record.Output.open()
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			sourceName, targetName := record.crossMoveStages()

			before, err := source.Stat(filepath.Join(from, "nested", "child.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if err := record.placeCrossMoveTarget(t.Context(), session, source, from, target, to); err != nil {
				t.Fatal(err)
			}
			if interrupted == "retirement" {
				stage, err := openRecoveryStage(source, sourceName, record.CrossMove.SourceStageID)
				if err != nil {
					t.Fatal(err)
				}
				err = errors.Join(moveUnoccupied(source, from, stage, recoveryAsset), stage.Close())
				if err != nil {
					t.Fatal(err)
				}
			}
			if interrupted == "cleanup" {
				if _, err := record.retireCrossMoveSource(t.Context(), session, workspace, source, from, target, to); err != nil {
					t.Fatal(err)
				}
				if err := record.removeCrossMoveRetired(t.Context(), source, sourceName, target, to); err != nil {
					t.Fatal(err)
				}
				stage, err := openRecoveryStage(target, targetName, record.CrossMove.TargetStageID)
				if err != nil {
					t.Fatal(err)
				}
				defer stage.Close()
				if err := removeEmptyRecoveryStage(target, stage, targetName, record.CrossMove.TargetStageID); err != nil {
					t.Fatal(err)
				}
			}
			// Reload the last durable phase and finish using a fresh grant.
			session = &Session{Workspace: session.Workspace, Context: t.Context(), Generation: rand.Text()}
			record, err = readOperationRecord(workspace, session, record.ID)
			if err != nil || record.Published != (interrupted == "cleanup") || record.CrossMove.Cleaned {
				t.Fatalf("prepare phase: %+v, %v", record, err)
			}
			want := Receipt{Action: Move, Path: record.Output.absolutePath(), OperationID: record.ID}
			receipt, err := record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
			if err != nil || receipt != want || !record.Published || !record.CrossMove.Cleaned {
				t.Fatalf("resume: %+v, phase %+v, error %v", receipt, record.CrossMove, err)
			}
			if _, err := source.Lstat(from); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("source survived completed move: %v", err)
			}
			if _, err := source.Lstat(sourceName); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("retirement stage survived completed move: %v", err)
			}
			after, err := target.Stat(filepath.Join(to, "nested", "child.txt"))
			if err != nil || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("metadata changed: before %v, after %v, error %v", before, after, err)
			}
			requireCrossMoveText(t, target, filepath.Join(to, "nested", "child.txt"), "original")
			if _, err := target.Stat(filepath.Join(to, "nested", "empty")); err != nil {
				t.Fatal(err)
			}

			inverse := operationRecord{
				Version: 1, ID: UndoToken(operationPrefix + rand.Text()), Workspace: record.Workspace,
				Created: time.Now().UnixNano(), Action: Move, UndoOf: record.ID,
				Source: &record.Output, Output: *record.Source, Result: record.Result,
			}
			if err := inverse.prepareCrossVolumeMove(t.Context(), workspace, false); err != nil {
				t.Fatal(err)
			}
			if _, err := inverse.resumeCrossVolumeMove(t.Context(), session, workspace, Receipt{}); err != nil {
				t.Fatal(err)
			}
			requireCrossMoveText(t, source, filepath.Join(from, "nested", "child.txt"), "original")
			// A completed replay must leave a newly reused output path alone.
			if err := os.WriteFile(want.Path, []byte("replacement"), 0o600); err != nil {
				t.Fatal(err)
			}
			replay, err := record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
			if err != nil || replay != want {
				t.Fatalf("completed replay: %+v, %v", replay, err)
			}
			requireCrossMoveText(t, target, to, "replacement")
		})
	}
}

func TestCrossMoveExecutorPreservesCollisionsAndUnknownChildren(t *testing.T) {
	session, workspace, record := prepareCrossMoveFixture(t)
	source, from, err := record.Source.open()
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, to, err := record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	sourceStage, _ := record.crossMoveStages()
	want := Receipt{Action: Move, Path: record.Output.absolutePath(), OperationID: record.ID}
	if err := target.WriteFile(to, []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	receipt, err := record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
	if !errors.Is(err, ErrConflict) || receipt != (Receipt{}) {
		t.Fatalf("occupied output: %+v, %v", receipt, err)
	}
	requireCrossMoveText(t, source, filepath.Join(from, "nested", "child.txt"), "original")
	requireCrossMoveText(t, target, to, "occupied")
	if err := target.Remove(to); err != nil {
		t.Fatal(err)
	}

	if err := record.placeCrossMoveTarget(t.Context(), session, source, from, target, to); err != nil {
		t.Fatal(err)
	}
	if _, err := record.retireCrossMoveSource(t.Context(), session, workspace, source, from, target, to); err != nil {
		t.Fatal(err)
	}
	latePath := filepath.Join(sourceStage, recoveryAsset, "late.txt")
	if err := source.WriteFile(latePath, []byte("late arrival"), 0o600); err != nil {
		t.Fatal(err)
	}
	receipt, err = record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
	if !errors.Is(err, ErrUndoChanged) || receipt != want || record.CrossMove.Cleaned {
		t.Fatalf("changed retirement: %+v, cleanup %+v, error %v", receipt, record.CrossMove, err)
	}
	requireCrossMoveText(t, source, latePath, "late arrival")
	requireCrossMoveText(t, source, filepath.Join(sourceStage, recoveryAsset, "nested", "child.txt"), "original")
	requireCrossMoveText(t, target, filepath.Join(to, "nested", "child.txt"), "original")
}

func TestCrossMoveExecutorPreservesDestinationEdits(t *testing.T) {
	for _, retired := range []bool{false, true} {
		phase := "placement"
		if retired {
			phase = "retirement"
		}
		t.Run(phase, func(t *testing.T) {
			session, workspace, record := prepareCrossMoveFixture(t)
			source, from, err := record.Source.open()
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			target, to, err := record.Output.open()
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			if err := record.placeCrossMoveTarget(t.Context(), session, source, from, target, to); err != nil {
				t.Fatal(err)
			}
			origin := from
			if retired {
				if _, err := record.retireCrossMoveSource(t.Context(), session, workspace, source, from, target, to); err != nil {
					t.Fatal(err)
				}
				stage, _ := record.crossMoveStages()
				origin = filepath.Join(stage, recoveryAsset)
			}
			child := filepath.Join("nested", "child.txt")
			live := filepath.Join(to, child)
			info, err := target.Stat(live)
			if err != nil {
				t.Fatal(err)
			}
			if err := target.WriteFile(live, []byte("modified"), info.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
			if err := target.Chtimes(live, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			want := Receipt{Action: Move, Path: record.Output.absolutePath(), OperationID: record.ID}
			result, err := record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
			if !errors.Is(err, ErrUndoChanged) || record.Published != retired || record.CrossMove.Cleaned ||
				retired && result != want || !retired && result != (Receipt{}) {
				t.Fatalf("modified destination: %+v, published %v, cleaned %v, error %v",
					result, record.Published, record.CrossMove.Cleaned, err)
			}
			requireCrossMoveText(t, source, filepath.Join(origin, child), "original")
			requireCrossMoveText(t, target, live, "modified")
		})
	}
}

func TestCrossMoveExecutorLeavesChangedSourceAfterPlacement(t *testing.T) {
	session, workspace, record := prepareCrossMoveFixture(t)
	source, from, err := record.Source.open()
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, to, err := record.Output.open()
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := record.placeCrossMoveTarget(t.Context(), session, source, from, target, to); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join("nested", "child.txt")
	if err := source.WriteFile(filepath.Join(from, child), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := Receipt{Action: Move, Path: record.Output.absolutePath(), OperationID: record.ID}
	result, err := record.resumeCrossVolumeMove(t.Context(), session, workspace, want)
	if !errors.Is(err, ErrSourceRevision) || result != want || record.Published {
		t.Fatalf("changed source: %+v, committed %v, error %v", result, record.Published, err)
	}
	requireCrossMoveText(t, source, filepath.Join(from, child), "changed")
	requireCrossMoveText(t, target, filepath.Join(to, child), "original")
}

func prepareCrossMoveFixture(t *testing.T) (*Session, *os.Root, operationRecord) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	destination := crossVolumeTestRoot(t, directory)
	origin := Root{ID: "origin", Path: directory}
	session := recoverySession(t, "cross-move", origin)
	session.Workspace.Roots = append(session.Workspace.Roots, destination)
	source, err := openPhysicalMount(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := openPhysicalMount(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	const name = "asset"
	if err := source.MkdirAll(filepath.Join(name, "nested", "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(name, "nested", "child.txt")
	if err := source.WriteFile(child, []byte("original"), 0o640); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1755522411, 123456700)
	if err := source.Chtimes(child, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := source.Chmod(filepath.Join(name, "nested"), 0o550); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, root := range session.Workspace.Roots {
				_ = os.Chmod(filepath.Join(root.Path, name, "nested"), 0o750)
			}
		})
	}
	items, err := captureUndoItems(t.Context(), source, name)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proofForOperation(source, name, items)
	if err != nil {
		t.Fatal(err)
	}
	input, err := captureUndoLocation(origin, source, name)
	if err != nil {
		t.Fatal(err)
	}
	location, err := input.operationLocation()
	if err != nil {
		t.Fatal(err)
	}
	output, err := captureUndoLocation(destination, target, name)
	if err != nil {
		t.Fatal(err)
	}
	final, err := output.operationLocation()
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := NewFiles(t.TempDir()).openRecovery(session, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	record := operationRecord{
		Version: 1, ID: UndoToken(operationPrefix + rand.Text()), Workspace: session.Workspace.ID,
		Created: time.Now().UnixNano(), Action: Move, Source: &location, Output: final, Result: proof,
	}
	if err := record.prepareCrossVolumeMove(t.Context(), workspace, false); err != nil {
		t.Fatal(err)
	}
	staged, _ := record.crossMoveStages()
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(origin.Path, staged, recoveryAsset, "nested"), 0o750)
	})
	return session, workspace, record
}

func requireCrossMoveText(t *testing.T, dir *os.Root, file, want string) {
	t.Helper()
	body, err := dir.ReadFile(file)
	if err != nil || string(body) != want {
		t.Fatalf("%s: read %q, want %q, error %v", file, body, want, err)
	}
}
