package library

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	testReplacePrevious = "previous text in the receipt\n"
	testReplaceCurrent  = "published text from the receipt\n"
)

type replaceUndoFixture struct {
	files   *Files
	session *Session
	path    string
	record  operationRecord
}

func newReplaceUndoFixture(t *testing.T) replaceUndoFixture {
	t.Helper()
	root := undoFixtureRoot(t)
	const relative = "source.txt"
	path := filepath.Join(root.Path, relative)
	writeUndoFixture(t, path, testReplaceCurrent)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	session := recoverySession(t, "replace-undo", root)
	files := NewFiles(t.TempDir())
	mount, err := openPhysicalMount(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	location, err := captureUndoLocation(root, mount, relative)
	if err != nil {
		t.Fatal(err)
	}
	output, err := location.operationLocation()
	if err != nil {
		t.Fatal(err)
	}
	items, err := captureUndoItems(t.Context(), mount, relative)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proofForOperation(mount, relative, items)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := files.openRecovery(session, true)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	id := UndoToken(operationPrefix + rand.Text())
	previous, err := writeReplaceBody(t.Context(), workspace, id, []byte(testReplacePrevious))
	if err != nil {
		t.Fatal(err)
	}
	record := operationRecord{
		Version: 1, ID: id, Workspace: session.Workspace.ID, Action: Replace, Published: true,
		Created: time.Now().UnixNano(), Output: output, Result: proof,
		Replace: &replaceUndoData{PreviousDigest: previous},
	}
	if err := writeOperationRecord(t.Context(), workspace, record, false); err != nil {
		t.Fatal(err)
	}
	return replaceUndoFixture{files: files, session: session, path: path, record: record}
}

func (fixture replaceUndoFixture) restart(t *testing.T) replaceUndoFixture {
	t.Helper()
	fixture.session.cancel()
	fixture.session = recoverySession(t, fixture.session.Workspace.ID, fixture.record.Output.Root)
	fixture.files = NewFiles(fixture.files.recoveryStateDir)
	return fixture
}

func TestImportedReplaceUndoReplaysAndCanBeReversed(t *testing.T) {
	fixture := newReplaceUndoFixture(t)
	undone, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID)
	if err != nil || undone.OperationID == "" || undone.OperationID != undone.UndoToken {
		t.Fatalf("undo did not create an inverse: %+v %v", undone, err)
	}
	assertRecoveryBytes(t, fixture.path, testReplacePrevious)
	fixture = fixture.restart(t)
	redo, err := fixture.files.Undo(t.Context(), fixture.session, undone.UndoToken)
	if err != nil || redo.UndoToken == "" || redo.UndoToken == undone.UndoToken {
		t.Fatalf("inverse could not be reversed: %+v %v", redo, err)
	}
	assertRecoveryBytes(t, fixture.path, testReplaceCurrent)
	replayed, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID)
	if err != nil || replayed != undone {
		t.Fatalf("forward replay returned a different inverse: %+v %v", replayed, err)
	}
	assertRecoveryBytes(t, fixture.path, testReplaceCurrent)
	if info, err := os.Stat(fixture.path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Fatalf("replacement lost original permissions: %v %v", info, err)
	}
	history, err := fixture.files.OperationHistory(t.Context(), fixture.session, 0, "", false)
	if err != nil || len(history.Items) != 3 {
		t.Fatalf("expected one history row per receipt: %+v %v", history, err)
	}
	encoded, err := json.Marshal(history)
	if err != nil || strings.Contains(string(encoded), "previous text") || strings.Contains(string(encoded), "published text") ||
		strings.Contains(string(encoded), fixture.record.Replace.PreviousDigest) || strings.Contains(string(encoded), replaceStagePrefix) {
		t.Fatalf("history exposed protected body or staging information: %v", err)
	}
	foreign := recoverySession(t, "foreign-replace", fixture.record.Output.Root)
	if _, err := fixture.files.Undo(t.Context(), foreign, undone.UndoToken); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatalf("foreign undo accepted: %v", err)
	}
}

func TestImportedReplaceUndoPreservesChangedSourceOrSidecar(t *testing.T) {
	for _, step := range []string{"source", "sidecar"} {
		t.Run(step, func(t *testing.T) {
			fixture := newReplaceUndoFixture(t)
			expected := testReplaceCurrent
			if step == "source" {
				info, err := os.Stat(fixture.path)
				if err != nil {
					t.Fatal(err)
				}
				expected = strings.Repeat("x", len(testReplaceCurrent))
				writeUndoFixture(t, fixture.path, expected)
				if err := os.Chtimes(fixture.path, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			} else {
				workspace, err := fixture.files.openRecovery(fixture.session, false)
				if err != nil {
					t.Fatal(err)
				}
				defer workspace.Close()
				writeUndoFixture(t, filepath.Join(workspace.Name(), string(fixture.record.ID)+".body"), "corrupt sidecar")
			}
			if _, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID); !errors.Is(err, ErrUndoChanged) {
				t.Fatalf("undo accepted a changed %s: %v", step, err)
			}
			assertRecoveryBytes(t, fixture.path, expected)
		})
	}
}

func TestImportedReplaceUndoResumesPublication(t *testing.T) {
	for _, step := range []string{"linked", "prepared", "retired", "published", "committed inverse",
		"committed forward", "unknown child", "changed backup", "missing sidecar"} {
		t.Run(step, func(t *testing.T) {
			fixture := newReplaceUndoFixture(t)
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
			committed := step != "linked" && step != "prepared" && step != "retired" && step != "published"
			keepStage := step == "unknown child" || step == "changed backup" || step == "missing sidecar"
			if step != "linked" {
				inverse, err := fixture.record.prepareReplaceInverse(t.Context(), workspace, output, stage, name, []byte(testReplacePrevious))
				if err != nil {
					t.Fatal(err)
				}
				if step != "prepared" {
					if err := moveUnoccupied(output, name, stage, replaceBackup); err != nil {
						t.Fatal(err)
					}
				}
				if step == "published" || committed {
					if err := moveUnoccupied(stage, replaceCandidate, output, name); err != nil {
						t.Fatal(err)
					}
				}
				if committed {
					inverse.Published = true
					if err := writeOperationRecord(t.Context(), workspace, inverse, true); err != nil {
						t.Fatal(err)
					}
					if step != "committed inverse" {
						if err := fixture.record.commitUndoAt(t.Context(), workspace, inverse.Created); err != nil {
							t.Fatal(err)
						}
					}
					switch step {
					case "unknown child":
						writeUndoFixture(t, filepath.Join(stage.Name(), "extra"), "late data")
					case "changed backup":
						writeUndoFixture(t, filepath.Join(stage.Name(), replaceBackup), "changed private backup")
					case "missing sidecar":
						if err := workspace.Remove(string(inverse.ID) + ".body"); err != nil {
							t.Fatal(err)
						}
					}
				} else {
					exact, err := fixture.files.OperationReceipt(t.Context(), fixture.session, inverse.ID, false)
					if err != nil || len(exact.Items) != 0 {
						t.Fatalf("pending inverse leaked into history: %+v %v", exact, err)
					}
				}
			}
			expected := testReplacePrevious
			if committed {
				expected = "live text edited after the commit"
				writeUndoFixture(t, fixture.path, expected)
			}
			fixture = fixture.restart(t)
			if step == "retired" {
				writeUndoFixture(t, fixture.path, "unrelated occupant")
				if _, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID); !errors.Is(err, ErrConflict) {
					t.Fatalf("retry accepted occupied destination: %v", err)
				}
				assertRecoveryBytes(t, fixture.path, "unrelated occupant")
				assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceBackup), testReplaceCurrent)
				if err := os.Remove(fixture.path); err != nil {
					t.Fatal(err)
				}
			}
			undo, err := fixture.files.Undo(t.Context(), fixture.session, fixture.record.ID)
			if err != nil || undo.UndoToken != fixture.record.InverseID {
				t.Fatalf("restart did not finish the reserved inverse: %+v %v", undo, err)
			}
			assertRecoveryBytes(t, fixture.path, expected)
			if keepStage {
				backup := testReplaceCurrent
				if step == "unknown child" {
					assertRecoveryBytes(t, filepath.Join(stage.Name(), "extra"), "late data")
				}
				if step == "changed backup" {
					backup = "changed private backup"
				}
				assertRecoveryBytes(t, filepath.Join(stage.Name(), replaceBackup), backup)
			} else if _, err := output.Lstat(fixture.record.Replace.Stage); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("completed undo left a private stage: %v", err)
			}
		})
	}
}
