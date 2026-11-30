package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const sftpPayload = "/transfer/payload"

type sftpEndpoint struct {
	Address string
	Slot    string
	HostKey ssh.PublicKey
	ToolKey ssh.Signer
	Cert    *ssh.Certificate
}

type sftpLease struct {
	TransferResult
	ID         string `json:"transfer_id"`
	Address    string `json:"ssh_address"`
	HostKey    string `json:"ssh_host_key"`
	Slot       string `json:"ssh_slot"`
	GzipBytes  int64  `json:"gzip_bytes,omitempty"`
	Resumable  bool   `json:"resumable,omitempty"`
	Upload     bool   `json:"upload,omitempty"`
	NextOffset int64  `json:"next_offset,omitempty"`
	PrefixSHA  string `json:"prefix_sha256,omitempty"`
}

func sftpPublicKey(tool ssh.Signer) string {
	return string(ssh.MarshalAuthorizedKey(tool.PublicKey()))
}

func (c *Client) beginSFTP(ctx context.Context, workspace Workspace, name string, arguments map[string]any) (sftpLease, sftpEndpoint, error) {
	var lease sftpLease
	tool, cert, err := c.sftpCredentials(ctx, workspace)
	if err != nil {
		return lease, sftpEndpoint{}, err
	}
	arguments["public_key"] = sftpPublicKey(tool)
	if policy, pinned := library.ActiveTransferPolicy(ctx); pinned && name != "sftp_resume" {
		arguments["policy_revision"] = policy.Revision()
	}
	if err := c.tool(ctx, "transfer."+name, workspace, arguments, &lease); err != nil {
		return lease, sftpEndpoint{}, err
	}
	endpoint, err := c.sftpEndpoint(lease, tool, cert)
	if err != nil && validLeaseID(lease.ID) {
		c.cancelSFTP(workspace, lease.ID)
	}
	return lease, endpoint, err
}

func (c *Client) receiveSFTP(ctx context.Context, workspace Workspace, lease sftpLease,
	endpoint sftpEndpoint, file *os.File, progress func(int64, int64)) error {
	expected := lease.TransferResult
	wire, wireSize := file, expected.Bytes
	if lease.GzipBytes != 0 {
		if lease.GzipBytes < 0 || lease.GzipBytes >= expected.Bytes {
			return ErrProtocol
		}
		packed, err := os.CreateTemp("", ".gasset-download-*.gz")
		if err != nil {
			return err
		}
		defer os.Remove(packed.Name())
		defer packed.Close()
		wire, wireSize = packed, lease.GzipBytes
	}
	err := endpoint.download(ctx, wire, 0, wireSize)
	if err != nil && ctx.Err() == nil {
		info, stageErr := wire.Stat()
		if stageErr != nil || info.Size() > wireSize {
			return errors.Join(err, stageErr)
		}
		if stageErr := wire.Sync(); stageErr != nil {
			return errors.Join(err, stageErr)
		}
		var result struct {
			Ready bool `json:"ready"`
		}
		if reauthorizeErr := c.tool(ctx, "transfer.sftp_download_resume", workspace, map[string]string{
			"transfer_id": lease.ID,
		}, &result); reauthorizeErr != nil || !result.Ready {
			return errors.Join(err, reauthorizeErr)
		}
		err = endpoint.download(ctx, wire, info.Size(), wireSize)
	}
	if err != nil {
		return err
	}
	if lease.GzipBytes != 0 {
		if err := library.CopyTransferPayload(ctx, file, wire, expected.Bytes, true); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	digest, err := transferFileDigest(ctx, file, expected.Bytes)
	if err != nil {
		return err
	}
	if digest != expected.Digest {
		return errors.New("the SFTP payload digest does not match")
	}
	if progress != nil {
		progress(expected.Bytes, expected.Bytes)
	}
	return nil
}

func (c *Client) sendSFTP(ctx context.Context, workspace Workspace, lease sftpLease,
	endpoint sftpEndpoint, file *os.File, size int64) error {
	if err := c.uploadWithDurableCheckpoints(ctx, workspace, lease, endpoint, file, 0, size); err != nil {
		if ctx.Err() != nil {
			return err
		}
		var checkpoint struct {
			Offset int64  `json:"next_offset"`
			Digest string `json:"sha256"`
		}
		if checkpointErr := c.tool(ctx, "transfer.sftp_upload_checkpoint", workspace, map[string]string{
			"transfer_id": lease.ID,
		}, &checkpoint); checkpointErr != nil {
			return errors.Join(err, checkpointErr)
		}
		if checkpoint.Offset < 0 || checkpoint.Offset > size || !validTransferDigest(checkpoint.Digest) {
			return ErrProtocol
		}
		digest, digestErr := transferFileDigest(ctx, file, checkpoint.Offset)
		if digestErr != nil {
			return errors.Join(err, digestErr)
		}
		if digest != checkpoint.Digest {
			return errors.New("the confirmed SFTP upload prefix differs from the local file")
		}
		return c.uploadWithDurableCheckpoints(ctx, workspace, lease, endpoint, file, checkpoint.Offset, size)
	}
	return nil
}

func (c *Client) uploadWithDurableCheckpoints(ctx context.Context, workspace Workspace, lease sftpLease,
	endpoint sftpEndpoint, file io.ReaderAt, offset, size int64) error {
	policy, _ := library.ActiveTransferPolicy(ctx)
	if !lease.Resumable || size-offset < policy.CheckpointBytes {
		return endpoint.upload(ctx, file, offset, size)
	}
	return endpoint.uploadCheckpointed(ctx, file, offset, size, policy.CheckpointBytes,
		func(next int64, digest string) error {
			var result struct {
				Next   int64  `json:"next_offset"`
				Digest string `json:"sha256"`
			}
			err := c.tool(ctx, "transfer.sftp_upload_confirm_prefix", workspace, map[string]any{
				"transfer_id": lease.ID, "next_offset": next, "sha256": digest,
			}, &result)
			if err == nil && (result.Next != next || result.Digest != digest) {
				err = ErrProtocol
			}
			if err == nil {
				c.recordUploadCheckpoint(ctx, lease.ID, next, digest)
			}
			return err
		})
}

func (c *Client) sftpCredentials(ctx context.Context, workspace Workspace) (ssh.Signer, *ssh.Certificate, error) {
	c.sftpMu.Lock()
	defer c.sftpMu.Unlock()
	if c.sftpKey == nil {
		var err error
		c.sftpKey, err = loadSFTPToolKey(c.sftpReference)
		if err != nil {
			return nil, nil, err
		}
	}
	if c.sftpCertificate == nil || c.sftpCertificate.ValidBefore <= uint64(time.Now().Add(time.Minute).Unix()) {
		var result struct {
			Certificate string `json:"certificate"`
		}
		if err := c.tool(ctx, "transfer.sftp_issue_credential", workspace, map[string]string{
			"public_key": sftpPublicKey(c.sftpKey),
		}, &result); err != nil {
			return nil, nil, err
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(result.Certificate))
		cert, ok := key.(*ssh.Certificate)
		if err != nil || !ok || cert.CertType != ssh.UserCert ||
			!bytes.Equal(cert.Key.Marshal(), c.sftpKey.PublicKey().Marshal()) {
			return nil, nil, ErrProtocol
		}
		c.sftpCertificate = cert
	}
	return c.sftpKey, c.sftpCertificate, nil
}

func loadSFTPToolKey(reference string) (ssh.Signer, error) {
	if reference != "" {
		if stored, err := getCredential(reference + "-key"); err == nil {
			seed, err := hex.DecodeString(stored)
			if err != nil || len(seed) != ed25519.SeedSize {
				return nil, errors.New("invalid SFTP tool key in credential storage")
			}
			private := ed25519.NewKeyFromSeed(seed)
			clear(seed)
			return ssh.NewSignerFromKey(private)
		}
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if reference != "" {
		seed := private.Seed()
		err := putCredential(reference+"-key", hex.EncodeToString(seed))
		clear(seed)
		if err != nil {
			return nil, err
		}
	}
	return ssh.NewSignerFromKey(private)
}

func (c *Client) sftpEndpoint(lease sftpLease, tool ssh.Signer, cert *ssh.Certificate) (sftpEndpoint, error) {
	if !validLeaseID(lease.ID) {
		return sftpEndpoint{}, ErrProtocol
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(lease.HostKey))
	if err != nil {
		return sftpEndpoint{}, ErrProtocol
	}
	address, err := url.Parse(c.endpoint)
	if err != nil {
		return sftpEndpoint{}, ErrProtocol
	}
	if address.Scheme == "http" {
		home, err := os.UserHomeDir()
		if err != nil {
			return sftpEndpoint{}, err
		}
		check, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
		if err != nil || check(lease.Address, &net.TCPAddr{}, key) != nil {
			return sftpEndpoint{}, errors.New("the resource server SSH host key is missing or changed in known_hosts")
		}
	}
	if err := c.pinSFTPHost(key); err != nil {
		return sftpEndpoint{}, err
	}
	return sftpEndpoint{Address: lease.Address, Slot: lease.Slot, HostKey: key, ToolKey: tool, Cert: cert}, nil
}

func (c *Client) pinSFTPHost(key ssh.PublicKey) error {
	c.sftpMu.Lock()
	defer c.sftpMu.Unlock()
	sum := sha256.Sum256(key.Marshal())
	observed := hex.EncodeToString(sum[:])
	if c.sftpHostPin == "" && c.sftpReference != "" {
		if pin, err := getCredential(c.sftpReference + "-host"); err == nil {
			c.sftpHostPin = pin
		} else if err := putCredential(c.sftpReference+"-host", observed); err != nil {
			return err
		}
	}
	if c.sftpHostPin != "" && c.sftpHostPin != observed {
		return errors.New("the resource server SSH host key changed")
	}
	c.sftpHostPin = observed
	return nil
}

func (c *Client) cancelSFTP(workspace Workspace, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.tool(ctx, "transfer.sftp_cancel", workspace, map[string]string{"transfer_id": id}, &struct{}{})
}

func findSFTPReceipt[T any](ctx context.Context, c *Client, workspace Workspace, id string) (T, error, bool) {
	var receipt struct {
		RequestID string `json:"request_id"`
		Tool      string `json:"tool_id"`
		State     string `json:"state"`
		Problem   string `json:"problem"`
		Result    T      `json:"result"`
	}
	err := c.tool(ctx, "operation.get", workspace, map[string]string{"request_id": id}, &receipt)
	if err != nil || receipt.RequestID != id || receipt.Tool != transferPrefix+"sftp_upload_commit" ||
		receipt.State != "completed" {
		var zero T
		return zero, nil, false
	}
	if receipt.Problem != "" {
		return receipt.Result, remoteError(receipt.Problem), true
	}
	return receipt.Result, nil, true
}

func (endpoint sftpEndpoint) withClient(ctx context.Context, use func(*sftp.Client) error) error {
	if endpoint.HostKey == nil || endpoint.ToolKey == nil || endpoint.Cert == nil ||
		!strings.HasPrefix(endpoint.Slot, "gasset-sftp-") {
		return errors.New("incomplete SFTP endpoint or credentials")
	}
	host, port, err := net.SplitHostPort(endpoint.Address)
	if err != nil || host == "" || port == "" {
		return errors.New("invalid SFTP address")
	}
	if !bytes.Equal(endpoint.Cert.Key.Marshal(), endpoint.ToolKey.PublicKey().Marshal()) {
		return errors.New("the SFTP certificate does not match the local tool key")
	}
	signer, err := ssh.NewCertSigner(endpoint.Cert, endpoint.ToolKey)
	if err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", endpoint.Address)
	if err != nil {
		return err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if err := raw.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	connection, channels, requests, err := ssh.NewClientConn(raw, endpoint.Address, &ssh.ClientConfig{
		User: endpoint.Slot, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.FixedHostKey(endpoint.HostKey),
	})
	if err != nil {
		return err
	}
	sshClient := ssh.NewClient(connection, channels, requests)
	defer sshClient.Close()
	client, err := sftp.NewClient(sshClient)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := use(client); err != nil {
		return err
	}
	return ctx.Err()
}

func (endpoint sftpEndpoint) upload(ctx context.Context, source io.ReaderAt, offset, size int64) error {
	return endpoint.uploadCheckpointed(ctx, source, offset, size, 0, nil)
}

func (endpoint sftpEndpoint) uploadCheckpointed(ctx context.Context, source io.ReaderAt, offset, size, step int64,
	confirm func(int64, string) error) error {
	if offset < 0 || size < offset {
		return errors.New("invalid SFTP upload range")
	}
	return endpoint.withClient(ctx, func(client *sftp.Client) (err error) {
		file, err := client.OpenFile(sftpPayload, os.O_WRONLY)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != offset {
			return errors.New("SFTP upload stage does not match its confirmed offset")
		}
		if confirm == nil {
			_, err = io.CopyN(io.NewOffsetWriter(file, offset), io.NewSectionReader(source, offset, size-offset), size-offset)
			return err
		}
		hash := sha256.New()
		if err := library.CopyTransferPayload(ctx, hash, io.NewSectionReader(source, 0, offset), offset, false); err != nil {
			return err
		}
		for at := offset; at < size; {
			n := min(step, size-at)
			writer := io.MultiWriter(io.NewOffsetWriter(file, at), hash)
			if _, err := io.CopyN(writer, io.NewSectionReader(source, at, n), n); err != nil {
				return err
			}
			at += n
			if err := confirm(at, hex.EncodeToString(hash.Sum(nil))); err != nil {
				return err
			}
		}
		return nil
	})
}

func (endpoint sftpEndpoint) download(ctx context.Context, destination io.WriterAt, offset, size int64) error {
	if offset < 0 || size < offset {
		return errors.New("invalid SFTP download range")
	}
	return endpoint.withClient(ctx, func(client *sftp.Client) (err error) {
		file, err := client.Open(sftpPayload)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != size {
			return errors.New("SFTP download snapshot size changed")
		}
		_, err = io.CopyN(io.NewOffsetWriter(destination, offset), io.NewSectionReader(file, offset, size-offset), size-offset)
		return err
	})
}
