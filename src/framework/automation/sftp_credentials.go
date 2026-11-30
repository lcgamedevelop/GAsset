package automation

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const defaultSSHCredentialDays = 365

// signSFTPToolKey signs a client key for a GAsset-only principal. The SSH slot
// must authorize that principal against a live lease before admitting a session.
func signSFTPToolKey(authority ssh.Signer, account, publicKey string, days int, now time.Time) (*ssh.Certificate, error) {
	principal, err := sftpPrincipal(account)
	if err != nil {
		return nil, err
	}
	if days < 1 || days > 3650 {
		return nil, errors.New("invalid SSH credential lifetime")
	}
	key, err := parseSFTPToolPublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	certificate := &ssh.Certificate{
		Key:             key,
		CertType:        ssh.UserCert,
		KeyId:           principal + "/" + ssh.FingerprintSHA256(key),
		ValidPrincipals: []string{principal},
		ValidAfter:      uint64(now.Add(-time.Minute).Unix()),
		ValidBefore:     uint64(now.AddDate(0, 0, days).Unix()),
	}
	if err := certificate.SignCert(rand.Reader, authority); err != nil {
		return nil, err
	}
	return certificate, nil
}

func parseSFTPToolPublicKey(wire string) (ssh.PublicKey, error) {
	if len(wire) > 1024 {
		return nil, errors.New("invalid SSH tool public key")
	}
	key, _, options, remainder, err := ssh.ParseAuthorizedKey([]byte(wire))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(options) != 0 || len(bytes.TrimSpace(remainder)) != 0 {
		return nil, errors.New("expected one Ed25519 SSH tool public key")
	}
	return key, nil
}

func sftpPrincipal(account string) (string, error) {
	if len(account) != 32 || strings.ToLower(account) != account {
		return "", errors.New("invalid SFTP account")
	}
	if _, err := hex.DecodeString(account); err != nil {
		return "", errors.New("invalid SFTP account")
	}
	return "gasset-sftp-" + account, nil
}
