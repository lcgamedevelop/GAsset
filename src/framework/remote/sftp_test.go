package remote

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPVerifiedHostAndResumeRanges(t *testing.T) {
	hostKey := testSFTPKey(t)
	toolKey := testSFTPKey(t)
	authority := testSFTPKey(t)
	const slot = "gasset-sftp-1"
	cert := &ssh.Certificate{Key: toolKey.PublicKey(), CertType: ssh.UserCert, ValidPrincipals: []string{slot},
		ValidBefore: uint64(time.Now().Add(time.Minute).Unix())}
	if err := cert.SignCert(rand.Reader, authority); err != nil {
		t.Fatal(err)
	}
	checker := ssh.CertChecker{IsUserAuthority: func(key ssh.PublicKey) bool {
		return bytes.Equal(key.Marshal(), authority.PublicKey().Marshal())
	}}
	config := &ssh.ServerConfig{PublicKeyCallback: checker.Authenticate}
	config.AddHostKey(hostKey)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	handlers := sftp.InMemHandler()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestSFTP(connection, config, handlers)
		}
	}()
	endpoint := sftpEndpoint{Address: listener.Addr().String(), Slot: slot, HostKey: hostKey.PublicKey(), ToolKey: toolKey, Cert: cert}
	if err := endpoint.withClient(t.Context(), func(client *sftp.Client) error {
		if err := client.Mkdir("/transfer"); err != nil {
			return err
		}
		file, err := client.Create(sftpPayload)
		if err != nil {
			return err
		}
		_, err = file.Write([]byte("already"))
		return errors.Join(err, file.Close())
	}); err != nil {
		t.Fatal(err)
	}
	body := []byte("already transferred")
	if err := endpoint.upload(t.Context(), bytes.NewReader(body), 0, int64(len(body))); err == nil {
		t.Fatal("unexpected stage offset was accepted")
	}
	if err := endpoint.upload(t.Context(), bytes.NewReader(body), 7, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "download"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(body[:7]); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.download(t.Context(), file, 7, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	result := make([]byte, len(body))
	if _, err := file.ReadAt(result, 0); err != nil || !bytes.Equal(body, result) {
		t.Fatalf("download: %q (%v)", result, err)
	}
	confirmed := filepath.Join(t.TempDir(), "verified")
	lease := sftpLease{TransferResult: TransferResult{Bytes: int64(len(body)), Digest: fmt.Sprintf("%x", sha256.Sum256(body))}}
	if err := library.CreateFileContext(t.Context(), confirmed, func(file *os.File) error {
		return (&Client{}).receiveSFTP(t.Context(), Workspace{}, lease, endpoint, file, nil)
	}); err != nil {
		t.Fatal(err)
	}
	original := bytes.Repeat([]byte("compressible content"), 10000)
	var packed bytes.Buffer
	gzipWriter := gzip.NewWriter(&packed)
	if _, err := gzipWriter.Write(original); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.withClient(t.Context(), func(client *sftp.Client) error {
		wire, err := client.OpenFile(sftpPayload, os.O_WRONLY|os.O_TRUNC)
		if err != nil {
			return err
		}
		_, err = wire.Write(packed.Bytes())
		return errors.Join(err, wire.Close())
	}); err != nil {
		t.Fatal(err)
	}
	compressedLease := sftpLease{TransferResult: TransferResult{
		Bytes: int64(len(original)), Digest: fmt.Sprintf("%x", sha256.Sum256(original)),
	}, GzipBytes: int64(packed.Len())}
	name := filepath.Join(t.TempDir(), "compressed")
	if err := library.CreateFileContext(t.Context(), name, func(file *os.File) error {
		return (&Client{}).receiveSFTP(t.Context(), Workspace{}, compressedLease, endpoint, file, nil)
	}); err != nil {
		t.Fatal(err)
	}
	unpacked, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(unpacked, original) {
		t.Fatalf("compressed download verification: %v", err)
	}
	endpoint.HostKey = testSFTPKey(t).PublicKey()
	if err := endpoint.download(t.Context(), file, 0, int64(len(body))); err == nil {
		t.Fatal("untrusted SSH host accepted")
	}
}

func testSFTPKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func serveTestSFTP(raw net.Conn, config *ssh.ServerConfig, handlers sftp.Handlers) {
	defer raw.Close()
	connection, channels, requests, err := ssh.NewServerConn(raw, config)
	if err != nil {
		return
	}
	defer connection.Close()
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			_ = incoming.Reject(ssh.UnknownChannelType, "expected session channel")
			continue
		}
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		defer channel.Close()
		for request := range requests {
			var subsystem struct{ Name string }
			accepted := request.Type == "subsystem" && ssh.Unmarshal(request.Payload, &subsystem) == nil && subsystem.Name == "sftp"
			_ = request.Reply(accepted, nil)
			if accepted {
				server := sftp.NewRequestServer(channel, handlers)
				defer server.Close()
				_ = server.Serve()
				return
			}
		}
	}
}
