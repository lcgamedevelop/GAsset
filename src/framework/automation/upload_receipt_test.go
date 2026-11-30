package automation

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUploadCommitReturnsPartialReceiptOnlyToGrantedScope(t *testing.T) {
	id := remoteIdentity{server: "server", account: "account", startup: "startup", generation: "1", workspace: "target"}
	broker := newTransferBroker(nil, nil, t.TempDir())
	defer broker.close()
	name := "copy (2).txt"
	receipt := uploadReceipt{Name: name, Path: "target/" + name, Bytes: 32, SHA256: "hash",
		OperationID: "operation-ABCDEFGHIJKLMNOPQRSTUVWXY2", UndoToken: "operation-ABCDEFGHIJKLMNOPQRSTUVWXY2"}
	key, err := broker.save(&transferLease{receipt: &receipt, receiptErr: errors.New("injected directory sync failure")})
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "published-upload", Version: "1"}, nil)
	registerTransfers(server, broker, id, true)
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	for _, workspace := range []string{id.workspace, id.workspace, "foreign"} {
		meta := map[string]any{
			"io.modelcontextprotocol/protocolVersion":    remoteProtocol,
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			"gasset.framework/server_id":                 id.server,
			"gasset.framework/account_id":                id.account,
			"gasset.framework/startup_id":                id.startup,
			"gasset.framework/grant_revision":            "1",
			"gasset.framework/scope": map[string]any{
				"kind": "workspace", "workspace_id": workspace, "generation": id.generation,
			},
		}
		data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": transferPrefix + "upload_commit", "_meta": meta, "arguments": transferID{ID: key}}})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(data))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		response := httptest.NewRecorder()
		if !remoteDiscover(response, request, id) {
			transport.ServeHTTP(response, request)
		}
		var body struct {
			Result struct {
				IsError bool `json:"isError"`
				Problem struct {
					Code    string        `json:"code"`
					Receipt uploadReceipt `json:"receipt"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || !body.Result.IsError {
			t.Fatalf("upload did not report the partial result: %s, %v", response.Body.String(), err)
		}
		problem := body.Result.Problem
		if workspace == id.workspace {
			if problem.Receipt != receipt || problem.Code != "operation_failed" {
				t.Fatalf("published result was lost on replay: %+v", problem)
			}
		} else if problem.Receipt != (uploadReceipt{}) || problem.Code != "permission_denied" {
			t.Fatalf("foreign scope received the upload result: %+v", problem)
		}
	}
}
