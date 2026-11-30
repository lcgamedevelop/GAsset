package host

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

// MCPCredentials loads the persistent identity and bearer for an owned state directory.
func MCPCredentials(directory, tokenPath string) (serverID, accountID, token string, err error) {
	if tokenPath == "" {
		tokenPath = filepath.Join(directory, "headless-token")
	}
	token, err = loadToken(tokenPath)
	if err != nil {
		return "", "", "", err
	}
	serverID, err = loadMCPIdentifier(filepath.Join(directory, "headless-server-id"), "")
	if err != nil {
		return "", "", "", err
	}
	accountID, err = loadMCPIdentifier(filepath.Join(directory, "headless-account-id"), MCPAccountIDForToken(token))
	return serverID, accountID, token, err
}

// MCPAccountIDForToken matches the legacy identity used before the account was
// persisted independently of its bearer.
func MCPAccountIDForToken(token string) string {
	account := sha256.Sum256([]byte("gasset.remote.account\x00" + token))
	return hex.EncodeToString(account[:16])
}

func loadToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		token := strings.TrimSpace(string(data))
		if len(token) < 24 {
			return "", errors.New("MCP token must contain at least 24 characters")
		}
		return token, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	var bytes [48]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(bytes[:16]) + "." + hex.EncodeToString(bytes[16:])
	return token, writeCredential(path, token)
}

func loadMCPIdentifier(path, initial string) (string, error) {
	value, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(value))
		if decoded, err := hex.DecodeString(id); err == nil && len(decoded) == 16 {
			return id, nil
		}
		return "", errors.New("invalid stored MCP identity")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if initial == "" {
		var bytes [16]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return "", err
		}
		initial = hex.EncodeToString(bytes[:])
	}
	return initial, writeCredential(path, initial)
}

func writeCredential(path, value string) error {
	return library.ReplaceFile(path, func(file *os.File) error {
		_, err := file.WriteString(value)
		return err
	})
}
