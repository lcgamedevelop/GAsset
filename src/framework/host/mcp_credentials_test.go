package host

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPAccountSurvivesKeyRotation(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "headless-token")
	first := strings.Repeat("a", 32)
	if err := writeCredential(path, first); err != nil {
		t.Fatal(err)
	}
	server, account, key, err := MCPCredentials(directory, "")
	if err != nil || key != first || account != MCPAccountIDForToken(first) {
		t.Fatalf("could not migrate the account identity: %v", err)
	}
	replacement := strings.Repeat("b", 32)
	if err := writeCredential(path, replacement); err != nil {
		t.Fatal(err)
	}
	gotServer, gotAccount, gotKey, err := MCPCredentials(directory, "")
	if err != nil || gotServer != server || gotAccount != account || gotKey != replacement {
		t.Fatalf("credential rotation did not preserve identities: %v", err)
	}
}
