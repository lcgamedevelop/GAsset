package library

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryArchivePreservesExplicitSelection(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "selection")
	if err := os.MkdirAll(filepath.Join(tree, "nested", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tree, ".gasset"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"nested/图片.dat": "payload", ".gasset/private": "secret", ".gitignore": "*.dat"} {
		if err := os.WriteFile(filepath.Join(tree, filepath.FromSlash(name)), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	source, err := CaptureImportSource(tree)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := source.WriteTreeArchive(t.Context(), &archive, nil); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := ExtractTransferTree(t.Context(), &archive, out); err != nil {
		t.Fatal(err)
	}
	if got, err := out.ReadFile(filepath.Join("nested", "图片.dat")); err != nil || string(got) != "payload" {
		t.Fatalf("copied file was %q, %v", got, err)
	}
	if info, err := out.Stat(filepath.Join("nested", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory was missing: %v", err)
	}
	if _, err := out.Stat(".gasset"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private directory was included: %v", err)
	}
}

func TestDirectoryArchiveRefusesUnsupportedEntries(t *testing.T) {
	tests := []struct {
		label   string
		entries []*tar.Header
	}{
		{"traversal", []*tar.Header{{Name: "../escaping", Typeflag: tar.TypeReg}}},
		{"symlink", []*tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../escaping"}}},
		{"hardlink", []*tar.Header{{Name: "link", Typeflag: tar.TypeLink, Linkname: "file"}}},
		{"duplicate", []*tar.Header{{Name: "file", Typeflag: tar.TypeReg}, {Name: "file", Typeflag: tar.TypeReg}}},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			var body bytes.Buffer
			writer := tar.NewWriter(&body)
			for _, header := range tt.entries {
				if err := writer.WriteHeader(header); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			out, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			if err := ExtractTransferTree(t.Context(), &body, out); err == nil {
				t.Fatal("unsupported entry accepted")
			}
		})
	}
}
