package automation

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"golang.org/x/crypto/ssh"
)

func TestSFTPToolCertificate(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	account := strings.Repeat("a", 32)
	now := time.Now().UTC().Truncate(time.Second)
	wireKey := string(ssh.MarshalAuthorizedKey(key))
	cert, err := signSFTPToolKey(authority, account, wireKey, defaultSSHCredentialDays, now)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := sftpPrincipal(account)
	if err != nil {
		t.Fatal(err)
	}
	checker := ssh.CertChecker{Clock: func() time.Time { return now }}
	if err := checker.CheckCert(principal, cert); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cert.SignatureKey.Marshal(), authority.PublicKey().Marshal()) ||
		!bytes.Equal(cert.Key.Marshal(), key.Marshal()) || cert.CertType != ssh.UserCert ||
		len(cert.Extensions) != 0 || cert.ValidBefore != uint64(now.AddDate(0, 0, 365).Unix()) {
		t.Fatalf("invalid SSH tool certificate: %+v", cert)
	}
	for _, other := range []string{"root", "gasset-sftp-" + strings.Repeat("b", 32)} {
		if err := checker.CheckCert(other, cert); err == nil {
			t.Fatalf("certificate accepted for %q", other)
		}
	}
	checker.Clock = func() time.Time { return now.AddDate(0, 0, 365) }
	if err := checker.CheckCert(principal, cert); err == nil {
		t.Fatal("expired certificate accepted")
	}
	if _, err := signSFTPToolKey(authority, account, wireKey+wireKey, defaultSSHCredentialDays, now); err == nil {
		t.Fatal("more than one submitted public key accepted")
	}
	directory := t.TempDir()
	lease := sftpSlotLease{
		Slot: "gasset-sftp-1", TransferID: rand.Text(), Account: account, Expires: now.Add(time.Hour),
		Authority: ssh.FingerprintSHA256(authority.PublicKey()), ToolKey: ssh.FingerprintSHA256(key),
	}
	if err := writeSFTPAdmission(directory, lease); err != nil {
		t.Fatal(err)
	}
	presented := base64.StdEncoding.EncodeToString(cert.Marshal())
	line, err := AuthorizeSFTPSlot(directory, lease.Slot, presented)
	if err != nil || line != "restrict,command=\"internal-sftp -R -d /transfer\" "+principal {
		t.Fatalf("download admission: %q (%v)", line, err)
	}
	if _, err := AuthorizeSFTPSlot(directory, "gasset-sftp-2", presented); err == nil {
		t.Fatal("certificate admitted to an unrelated slot")
	}
	lease.Upload = true
	if err := writeSFTPAdmission(directory, lease); err != nil {
		t.Fatal(err)
	}
	line, err = AuthorizeSFTPSlot(directory, lease.Slot, presented)
	if err != nil || line != "restrict,command=\"internal-sftp -d /transfer\" "+principal {
		t.Fatalf("upload admission: %q (%v)", line, err)
	}
	if err := os.Remove(filepath.Join(directory, lease.Slot+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := AuthorizeSFTPSlot(directory, lease.Slot, presented); err == nil {
		t.Fatal("revoked lease still admitted new sessions")
	}
}

func TestSFTPUploadCheckpointAndPublish(t *testing.T) {
	ctx := t.Context()
	state, mount := t.TempDir(), t.TempDir()
	session, err := library.OpenSession(ctx, state, library.Workspace{
		ID: "fixture", Roots: []library.Root{{ID: "root", Path: mount}},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	drain, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no no-op executable for the slot fixture")
	}
	host := &SFTPHost{
		settings: sftpHostSettings{SlotRoot: t.TempDir(), AdmissionDir: t.TempDir(), DrainCommand: drain, Slots: 1},
		busy:     make(map[string]bool),
	}
	if err := os.MkdirAll(filepath.Dir(host.payload("gasset-sftp-1")), 0o700); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host.ca, err = ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	host.settings.ValidityDays = defaultSSHCredentialDays
	options := Options{
		Remote: &RemoteHost{ServerID: "fixture-host", StateDirectory: state, SFTP: host},
	}
	server, err := StartWith(session, library.NewFiles(state), nil, true, options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, workspaces, err := remote.ConnectLocal(ctx, server.Grant.Endpoint, server.Grant.Token, remote.Identity{})
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("SFTP fixture workspace: %+v (%v)", workspaces, err)
	}
	defer client.Close()
	workspace := workspaces[0]
	capabilities, err := client.TransferCapabilities(ctx, workspace)
	if err != nil || !capabilities.SFTP || !capabilities.Upload || !capabilities.DownloadTree || !capabilities.DirectoryIdentity {
		t.Fatalf("SFTP discovery: %+v (%v)", capabilities, err)
	}
	call := func(name string, args, result any) {
		t.Helper()
		if err := client.CallTool(ctx, transferPrefix+name, workspace, args, result); err != nil {
			t.Fatal(err)
		}
	}
	body := []byte("verified SFTP upload")
	const name = "verify.txt"
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	publicKey := string(ssh.MarshalAuthorizedKey(host.ca.PublicKey()))
	var credential sftpCredential
	call("sftp_issue_credential", sftpToolKey{PublicKey: publicKey}, &credential)
	certificate, _, _, _, err := ssh.ParseAuthorizedKey([]byte(credential.Certificate))
	if err != nil {
		t.Fatal(err)
	}
	var opened sftpTransferReply
	call("sftp_upload_begin", map[string]any{
		"root_id": "root", "directory": "", "name": name, "bytes": len(body), "sha256": digest, "public_key": publicKey,
	}, &opened)
	if _, err := AuthorizeSFTPSlot(host.settings.AdmissionDir, opened.Slot, base64.StdEncoding.EncodeToString(certificate.Marshal())); err != nil {
		t.Fatalf("SFTP admission: %v", err)
	}
	request := transferID{ID: opened.ID}
	payload := host.payload(opened.Slot)
	if err := os.WriteFile(payload, body[:8], 0o600); err != nil {
		t.Fatal(err)
	}
	var checkpoint sftpCheckpoint
	call("sftp_upload_checkpoint", request, &checkpoint)
	if checkpoint.Next != 8 || checkpoint.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body[:8])) {
		t.Fatalf("SFTP checkpoint: %+v", checkpoint)
	}
	if err := os.WriteFile(payload, body, 0o600); err != nil {
		t.Fatal(err)
	}
	var published uploadReceipt
	call("sftp_upload_commit", request, &published)
	if published.Path != name || published.OperationID == "" {
		t.Fatalf("SFTP publish: %+v", published)
	}
	var replayed uploadReceipt
	call("sftp_upload_commit", request, &replayed)
	if replayed != published {
		t.Fatalf("SFTP publish replay: %+v", replayed)
	}
	if result, err := os.ReadFile(filepath.Join(mount, name)); err != nil || !bytes.Equal(result, body) {
		t.Fatalf("published content: %q (%v)", result, err)
	}
	var fingerprint library.TransferFingerprint
	call("sftp_compare_target", map[string]string{"root_id": "root", "directory": "", "name": name}, &fingerprint)
	if !fingerprint.Exists || fingerprint.Directory || fingerprint.SHA256 != digest || fingerprint.Bytes != int64(len(body)) {
		t.Fatalf("SFTP destination fingerprint: %+v", fingerprint)
	}
	if _, err := os.Stat(payload); !os.IsNotExist(err) {
		t.Fatalf("slot payload was retained: %v", err)
	}
	root := remote.Root{ID: "root", AllowedPaths: []string{""}}
	rootID, err := client.SFTPDirectoryIdentity(ctx, workspace, root, "")
	if err != nil {
		t.Fatal(err)
	}
	updatedBody := bytes.Repeat([]byte{0, 254, 113, 69}, 70<<10)
	updatedDigest := fmt.Sprintf("%x", sha256.Sum256(updatedBody))
	beginUpdate := func(expected string) sftpTransferReply {
		t.Helper()
		var update sftpTransferReply
		call("sftp_upload_begin", map[string]any{
			"root_id": "root", "directory": "", "name": name, "bytes": len(updatedBody), "sha256": updatedDigest,
			"public_key": publicKey, "directory_identity": rootID, "target_sha256": expected,
		}, &update)
		if err := os.WriteFile(host.payload(update.Slot), updatedBody, 0o600); err != nil {
			t.Fatal(err)
		}
		return update
	}
	update := beginUpdate(digest)
	var replaced uploadReceipt
	call("sftp_upload_commit", transferID{ID: update.ID}, &replaced)
	if replaced.Path != name || replaced.UndoToken == "" {
		t.Fatalf("guarded replacement: %+v", replaced)
	}
	if actual, err := os.ReadFile(filepath.Join(mount, name)); err != nil || !bytes.Equal(actual, updatedBody) {
		t.Fatalf("binary replacement did not publish its bytes: %v", err)
	}
	var restored library.Receipt
	err = client.CallTool(ctx, "file_undo", workspace, UndoFileRequest{Token: replaced.UndoToken}, &restored)
	if err != nil {
		t.Fatal(err)
	}
	if actual, err := os.ReadFile(filepath.Join(mount, name)); err != nil || !bytes.Equal(actual, body) {
		t.Fatalf("binary undo did not recover its old bytes: %v", err)
	}
	update = beginUpdate(updatedDigest)
	if err := client.CallTool(ctx, sftpCommitTool, workspace, transferID{ID: update.ID}, &replaced); err == nil {
		t.Fatal("SFTP replaced a file with a stale target digest")
	}
	call("sftp_cancel", transferID{ID: update.ID}, &struct{}{})
	if actual, err := os.ReadFile(filepath.Join(mount, name)); err != nil || !bytes.Equal(actual, body) {
		t.Fatalf("stale update changed its target: %v", err)
	}
	var directories [4]string
	for index := range directories {
		dir := fmt.Sprintf("branch-%d", index)
		var created library.Receipt
		err := client.CallTool(ctx, "file_action", workspace, ActionRequest{
			Action: library.NewFolder, DestinationRoot: "root", Name: dir, DirectoryIdentity: rootID,
		}, &created)
		if err != nil || created.DirectoryIdentity == "" {
			t.Fatalf("pinned folder create: %+v (%v)", created, err)
		}
		directories[index] = created.DirectoryIdentity
	}
	var raw, compressed bytes.Buffer
	archive := tar.NewWriter(&raw)
	members := make([]sftpBatchUploadMember, 0, library.TransferSmallFileCount)
	memberBytes := func(name string) []byte { return fmt.Appendf(nil, "%s %s", path.Dir(name), body) }
	for index := range library.TransferSmallFileCount {
		dir := index % len(directories)
		name := fmt.Sprintf("branch-%d/small-%03d.txt", dir, index/len(directories))
		content := memberBytes(name)
		members = append(members, sftpBatchUploadMember{Path: name, ParentID: directories[dir]})
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var batchLease sftpTransferReply
	call("sftp_upload_begin", map[string]any{
		"root_id": "root", "directory": "", "name": "batch", "bytes": raw.Len(), "sha256": fmt.Sprintf("%x", sha256.Sum256(raw.Bytes())),
		"public_key": publicKey, "batch": true, "tree": true, "gzip_bytes": compressed.Len(), "members": members, "directory_identity": rootID,
	}, &batchLease)
	if batchLease.GzipBytes != int64(compressed.Len()) {
		t.Fatal("batch did not negotiate compressed bytes")
	}
	if err := os.WriteFile(host.payload(batchLease.Slot), compressed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var batchReceipt uploadReceipt
	call("sftp_upload_commit", transferID{ID: batchLease.ID}, &batchReceipt)
	if batchReceipt.Batch == nil || len(batchReceipt.Batch.Items) != library.TransferSmallFileCount {
		t.Fatalf("batch receipts: %+v", batchReceipt)
	}
	for _, item := range batchReceipt.Batch.Items {
		stored, err := os.ReadFile(filepath.Join(mount, item.Member))
		if item.Path != item.Member || item.Name != path.Base(item.Member) || item.OperationID == "" || err != nil || !bytes.Equal(stored, memberBytes(item.Member)) {
			t.Fatalf("published batch item: %+v (%v)", item, err)
		}
	}
	var batchRequests []map[string]any
	deadline := time.Now().Add(6 * time.Second)
	for len(batchRequests) != library.TransferSmallFileCount {
		if time.Now().After(deadline) {
			t.Fatalf("indexed %d small files", len(batchRequests))
		}
		batchRequests = batchRequests[:0]
		for index := range directories {
			page, err := client.Browse(ctx, workspace, root, fmt.Sprintf("branch-%d", index), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Entries {
				batchRequests = append(batchRequests, map[string]any{"name": item.Path, "asset_id": item.AssetID, "revision": item.Revision})
			}
		}
		if len(batchRequests) != library.TransferSmallFileCount {
			time.Sleep(20 * time.Millisecond)
		}
	}
	var downloaded sftpTransferReply
	call("sftp_download_batch_begin", map[string]any{
		"root_id": "root", "directory": "", "items": batchRequests, "public_key": publicKey,
	}, &downloaded)
	if downloaded.GzipBytes == 0 || downloaded.GzipBytes >= downloaded.Bytes {
		t.Fatalf("small-file download did not compress: %+v", downloaded)
	}
	wire, err := os.Open(host.payload(downloaded.Slot))
	if err != nil {
		t.Fatal(err)
	}
	var decoded bytes.Buffer
	decodeErr := library.CopyTransferPayload(ctx, &decoded, wire, downloaded.Bytes, true)
	_ = wire.Close()
	if decodeErr != nil || fmt.Sprintf("%x", sha256.Sum256(decoded.Bytes())) != downloaded.SHA256 {
		t.Fatalf("download batch checksum: %v", decodeErr)
	}
	reader := tar.NewReader(&decoded)
	for range library.TransferSmallFileCount {
		header, err := reader.Next()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil || !bytes.Equal(data, memberBytes(header.Name)) {
			t.Fatalf("downloaded member %q: %q (%v)", header.Name, data, err)
		}
	}
	var cancelled map[string]bool
	call("sftp_cancel", transferID{ID: downloaded.ID}, &cancelled)
	if !cancelled["canceled"] {
		t.Fatal("download batch slot did not retire")
	}
	if err := os.Rename(filepath.Join(mount, "branch-0"), filepath.Join(mount, "former-branch")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(mount, "branch-0"), 0o700); err != nil {
		t.Fatal(err)
	}
	err = client.CallTool(ctx, transferPrefix+"sftp_upload_begin", workspace, map[string]any{
		"root_id": "root", "directory": "", "name": "batch", "bytes": raw.Len(), "sha256": fmt.Sprintf("%x", sha256.Sum256(raw.Bytes())),
		"public_key": publicKey, "batch": true, "tree": true, "members": members, "directory_identity": rootID,
	}, &batchLease)
	if err == nil {
		t.Fatal("accepted a batch against a replaced destination directory")
	}
	options.Token = server.Grant.Token
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := StartWith(session, library.NewFiles(state), nil, true, options)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	reconnected, renewed, err := remote.ConnectLocal(ctx, restarted.Grant.Endpoint, restarted.Grant.Token, remote.Identity{})
	if err != nil || len(renewed) != 1 {
		t.Fatalf("reconnect SFTP fixture: %+v (%v)", renewed, err)
	}
	defer reconnected.Close()
	if err := reconnected.CallTool(ctx, sftpCommitTool, renewed[0], request, &replayed); err != nil || replayed != published {
		t.Fatalf("durable SFTP receipt: %+v (%v)", replayed, err)
	}
	var batchOutcome library.CommandReceipt
	err = reconnected.CallTool(ctx, "gasset.framework.operation.get", renewed[0], map[string]string{"request_id": batchLease.ID}, &batchOutcome)
	if err != nil || batchOutcome.State != "completed" || batchOutcome.Result["sha256"] != batchReceipt.SHA256 {
		t.Fatalf("durable small-file batch receipt: %+v (%v)", batchOutcome, err)
	}
}
