package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestImportBatchResumesAtTheConflictingItem(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	root := library.Root{ID: "read-write mount", Path: to}
	session := &library.Session{Context: t.Context(), Workspace: library.Workspace{Roots: []library.Root{root}}}
	target, err := session.CaptureImportTarget(t.Context(), library.ViewState{RootID: root.ID}, library.Entry{})
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, contents string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != contents {
			t.Fatalf("read %s: got %q, %v, want %q", path, data, err, contents)
		}
	}
	var sources []library.ImportSource
	for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
		path := filepath.Join(from, name)
		write(path, "imported "+name)
		source, err := library.CaptureImportSource(path)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, source)
	}
	write(filepath.Join(to, "second.txt"), "existing second")
	write(filepath.Join(to, "third.txt"), "existing third")
	files := &library.Files{}
	result := fileImportResult{target: target, sources: sources}
	copyImportBatch(t.Context(), files, &result, preferences.AskConflicts, false)
	if result.err != nil || !result.conflict || result.next != 1 || len(result.receipts) != 1 {
		t.Fatalf("could not pause after the first committed copy: %+v", result)
	}
	result = fileImportResult{target: target, sources: sources, next: result.next}
	copyImportBatch(t.Context(), files, &result, preferences.AskConflicts, true)
	if result.err != nil || !result.conflict || result.next != 2 || len(result.receipts) != 1 {
		t.Fatalf("the keep-both choice should apply only to the current conflict: %+v", result)
	}
	result = fileImportResult{target: target, sources: sources, next: result.next}
	copyImportBatch(t.Context(), files, &result, preferences.SkipConflicts, false)
	if result.err != nil || result.conflict || result.next != 3 || result.skipped != 1 || len(result.receipts) != 0 {
		t.Fatalf("the skip policy should skip the remaining conflict: %+v", result)
	}
	check(filepath.Join(to, "first.txt"), "imported first.txt")
	check(filepath.Join(to, "second.txt"), "existing second")
	check(filepath.Join(to, "second (2).txt"), "imported second.txt")
	check(filepath.Join(to, "third.txt"), "existing third")
}
