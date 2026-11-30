package library

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteRecordsExactTextAndUndoAcrossRestart(t *testing.T) {
	root, state := undoFixtureRoot(t), t.TempDir()
	session := recoverySession(t, "write-history", root)
	files := NewFiles(state)
	request := FileRequest{Action: Write, Session: session, DestinationRoot: root,
		Name: "notes.txt", Contents: []byte("\ufeff记录\r\n")}
	original := requireUndoReceipt(t, files, request)
	if original.OperationID == "" || original.OperationID != original.UndoToken {
		t.Fatalf("write did not persist its receipt: %+v", original)
	}
	for _, invalid := range []string{"\x00", "\xff", strings.Repeat("x", maxReplaceUndoBytes+1)} {
		invalidRequest := request
		invalidRequest.Name, invalidRequest.Contents = "invalid.txt", []byte(invalid)
		if _, err := files.Execute(t.Context(), invalidRequest); err == nil {
			t.Fatal("accepted invalid text")
		}
	}
	if _, err := os.Stat(filepath.Join(root.Path, "invalid.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid write left an output: %v", err)
	}
	request.Contents = nil
	if _, err := files.Execute(t.Context(), request); !errors.Is(err, ErrConflict) {
		t.Fatalf("write replaced an occupied name: %v", err)
	}
	request.KeepBoth = true
	empty := requireUndoReceipt(t, files, request)
	if data, err := os.ReadFile(empty.Path); err != nil || len(data) != 0 || empty.Path == original.Path {
		t.Fatalf("write failed to keep both files: %q, %v", data, err)
	}
	if data, err := os.ReadFile(original.Path); err != nil || string(data) != "\ufeff记录\r\n" {
		t.Fatalf("write changed the authored bytes: %q, %v", data, err)
	}
	files = NewFiles(state)
	history, err := files.OperationReceipt(t.Context(), session, original.OperationID, true)
	if err != nil || len(history.Items) != 1 || history.Items[0].Action != Write {
		t.Fatalf("write missing from history after restart: %+v, %v", history, err)
	}
	inverse, err := files.Undo(t.Context(), session, original.UndoToken)
	if err != nil || inverse.OperationID == "" || inverse.OperationID == original.OperationID {
		t.Fatalf("write undo did not persist its inverse: %+v, %v", inverse, err)
	}
	if _, err := os.Stat(original.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undo left the original output: %v", err)
	}
}

func TestCopyConflictAndKeepBoth(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	source := filepath.Join(from, "plan.txt")
	if err := os.WriteFile(source, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(to, "plan.txt"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	files := &Files{}
	request := FileRequest{
		Action: Copy, SourceRoot: Root{Path: from}, DestinationRoot: Root{Path: to}, Directory: ".",
		Source: Entry{Relative: "plan.txt", Name: "plan.txt", Modified: info.ModTime().UnixNano(), Size: info.Size()},
	}
	if _, err := files.Execute(t.Context(), request); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	request.KeepBoth = true
	receipt, err := files.Execute(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{receipt.Path: "source", filepath.Join(to, "plan.txt"): "existing"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Errorf("%s: %q, %v", filepath.Base(path), data, err)
		}
	}
}

func TestWorkspaceSettingsRejectPriorLayouts(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "workspaces.json")
	if err := os.WriteFile(path, []byte(`{"version":0,"workspaces":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkspaces(directory); err == nil {
		t.Fatal("opened unsupported workspace settings")
	}
}

func TestMoveBetweenRootsPreservesAnExistingDestination(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	origin := filepath.Join(from, "plan")
	if err := os.Mkdir(origin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origin, "asset.txt"), []byte("asset"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(to, "plan"), 0o700); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(from)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	destination, err := os.OpenRoot(to)
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()
	if err := moveUnoccupied(source, "plan", destination, "plan"); !errors.Is(err, ErrConflict) {
		t.Fatalf("exclusive move returned %v", err)
	}
	if err := moveUnoccupied(source, "plan", destination, "plan (2)"); err != nil {
		t.Fatal(err)
	}
	data, err := destination.ReadFile(filepath.Join("plan (2)", "asset.txt"))
	if err != nil || string(data) != "asset" {
		t.Fatalf("moved content was %q, %v", data, err)
	}
	if _, err := source.Stat("plan"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the moved directory remains at its old path: %v", err)
	}
}
