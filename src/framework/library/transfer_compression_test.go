package library

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestTransferCompressionThresholdsAndBoundedDecode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int64
		count int
		want  bool
	}{
		{"small file", 1024, 0, false},
		{"large file", transferCompressionBytes, 0, true},
		{"few small files", 0, TransferSmallFileCount - 1, false},
		{"small-file batch", 0, TransferSmallFileCount, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := os.Create(filepath.Join(t.TempDir(), "original"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			size := tc.size
			if tc.count == 0 {
				if err := file.Truncate(size); err != nil {
					t.Fatal(err)
				}
			} else {
				archive := tar.NewWriter(file)
				for index := range tc.count {
					if err := archive.WriteHeader(&tar.Header{Name: fmt.Sprintf("%d.txt", index), Mode: 0o600, Size: 1}); err != nil {
						t.Fatal(err)
					}
					if _, err := archive.Write([]byte("x")); err != nil {
						t.Fatal(err)
					}
				}
				if err := archive.Close(); err != nil {
					t.Fatal(err)
				}
				size, err = file.Seek(0, io.SeekCurrent)
				if err != nil {
					t.Fatal(err)
				}
			}
			packed, wire, err := CompressTransfer(t.Context(), file, size, tc.count > 0, t.TempDir())
			if err != nil || (packed != nil) != tc.want {
				t.Fatalf("compress: wire=%d, %v", wire, err)
			}
			if packed == nil {
				return
			}
			defer packed.Close()
			var decoded bytes.Buffer
			if err := CopyTransferPayload(t.Context(), &decoded, packed, size, true); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(file.Name())
			if err != nil || !bytes.Equal(decoded.Bytes(), original) {
				t.Fatal("decoded bytes differ")
			}
			if _, err := packed.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			decoded.Reset()
			if err := CopyTransferPayload(t.Context(), &decoded, packed, size-1, true); err == nil || int64(decoded.Len()) != size-1 {
				t.Fatal("decoder accepted data above the declared limit")
			}
		})
	}
}
