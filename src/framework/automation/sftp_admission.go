package automation

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"golang.org/x/crypto/ssh"
)

const maxSFTPCertificateBytes = 4096

type sftpSlotLease struct {
	Slot       string    `json:"slot"`
	TransferID string    `json:"transfer_id"`
	Account    string    `json:"account"`
	Authority  string    `json:"authority"`
	ToolKey    string    `json:"tool_key"`
	Upload     bool      `json:"upload"`
	Expires    time.Time `json:"expires"`
}

// AuthorizeSFTPSlot returns one OpenSSH authorized-principals line for a
// certificate bound to the current lease for the requested OS account.
func AuthorizeSFTPSlot(directory, slot, presented string) (string, error) {
	if !validSFTPSlot(slot) || len(presented) > base64.StdEncoding.EncodedLen(maxSFTPCertificateBytes) {
		return "", errors.New("invalid SFTP slot request")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	entry, err := root.Lstat(slot + ".json")
	if err != nil || !entry.Mode().IsRegular() || entry.Size() > 4096 {
		return "", errors.New("SFTP slot is unavailable")
	}
	file, err := root.Open(slot + ".json")
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(entry, opened) {
		return "", errors.New("SFTP slot admission changed")
	}
	var lease sftpSlotLease
	decoder := json.NewDecoder(io.LimitReader(file, 4096))
	if err := decoder.Decode(&lease); err != nil {
		return "", err
	}
	if lease.Slot != slot || !validSFTPLease(lease) || !time.Now().Before(lease.Expires) {
		return "", errors.New("SFTP slot has no active lease")
	}
	wire, err := base64.StdEncoding.Strict().DecodeString(presented)
	if err != nil {
		return "", errors.New("invalid SSH tool certificate")
	}
	key, err := ssh.ParsePublicKey(wire)
	if err != nil {
		return "", errors.New("invalid SSH tool certificate")
	}
	cert, ok := key.(*ssh.Certificate)
	if !ok || cert.CertType != ssh.UserCert || ssh.FingerprintSHA256(cert.SignatureKey) != lease.Authority ||
		ssh.FingerprintSHA256(cert.Key) != lease.ToolKey {
		return "", errors.New("SSH tool certificate does not match the lease")
	}
	principal, err := sftpPrincipal(lease.Account)
	if err != nil {
		return "", err
	}
	checker := ssh.CertChecker{}
	if err := checker.CheckCert(principal, cert); err != nil {
		return "", err
	}
	command := "internal-sftp -R -d /transfer"
	if lease.Upload {
		command = "internal-sftp -d /transfer"
	}
	return fmt.Sprintf("restrict,command=%q %s", command, principal), nil
}

func writeSFTPAdmission(directory string, lease sftpSlotLease) error {
	if !validSFTPLease(lease) || !time.Now().Before(lease.Expires) {
		return errors.New("invalid SFTP lease admission")
	}
	return library.ReplaceFile(filepath.Join(directory, lease.Slot+".json"), func(file *os.File) error {
		return json.NewEncoder(file).Encode(lease)
	})
}

func validSFTPLease(lease sftpSlotLease) bool {
	_, err := sftpPrincipal(lease.Account)
	return err == nil && validSFTPSlot(lease.Slot) && len(lease.TransferID) == 26 &&
		strings.HasPrefix(lease.Authority, "SHA256:") && strings.HasPrefix(lease.ToolKey, "SHA256:")
}

func validSFTPSlot(slot string) bool {
	suffix, ok := strings.CutPrefix(slot, "gasset-sftp-")
	if !ok || len(suffix) < 1 || len(suffix) > 4 {
		return false
	}
	return strings.IndexFunc(suffix, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
