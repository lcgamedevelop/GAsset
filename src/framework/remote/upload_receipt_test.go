package remote

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestUploadPreservesValidatedPartialReceipt(t *testing.T) {
	body := []byte("published snapshot")
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := library.CaptureImportSource(path)
	if err != nil {
		t.Fatal(err)
	}
	const id = library.UndoToken("operation-ABCDEFGHIJKLMNOPQRSTUVWXY2")
	want := TransferResult{Name: "notes (2).txt", Path: "Assets/notes (2).txt", Bytes: int64(len(body)),
		Digest: fmt.Sprintf("%x", sha256.Sum256(body)), OperationID: id, UndoToken: id}
	var badPath atomic.Bool
	var cancels atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int `json:"id"`
			Params struct {
				Tool string `json:"name"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		var result any
		switch req.Params.Tool {
		case transferPrefix + "upload_begin":
			result = toolResult(transferOffset{ID: "fixture"})
		case transferPrefix + "upload_write":
			result = toolResult(transferOffset{ID: "fixture", Next: int64(len(body))})
		case transferPrefix + "upload_commit":
			receipt := want
			if badPath.Load() {
				receipt.Path = "Private/notes (2).txt"
			}
			result = map[string]any{"isError": true, "structuredContent": map[string]any{
				"code": "operation_failed", "receipt": receipt}}
		case transferPrefix + "cancel":
			cancels.Add(1)
			result = toolResult(map[string]bool{"canceled": true})
		default:
			t.Errorf("unexpected transfer tool: %s", req.Params.Tool)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	client := &Client{endpoint: server.URL + "/mcp", transport: server.Client()}
	workspace := Workspace{ID: "fixture", Generation: "1", Open: true}
	root := Root{ID: "mount", AllowedPaths: []string{"Assets"}}
	receipt, err := client.Upload(t.Context(), workspace, root, "Assets", source, true, nil)
	if receipt != want || !errors.Is(err, ErrTransferPublished) || cancels.Load() != 0 {
		t.Fatalf("published result was lost or canceled: %+v, %v, %d", receipt, err, cancels.Load())
	}
	badPath.Store(true)
	receipt, err = client.Upload(t.Context(), workspace, root, "Assets", source, true, nil)
	if receipt != (TransferResult{}) || !errors.Is(err, ErrProtocol) || cancels.Load() != 1 {
		t.Fatalf("unrelated result was trusted: %+v, %v, %d", receipt, err, cancels.Load())
	}
}
