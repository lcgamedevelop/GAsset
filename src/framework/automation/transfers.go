package automation

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	transferChunk           = 128 << 10
	transferMaxBytes  int64 = 1 << 30
	transferMaxActive       = 16
	transferMaxLeases       = 64
	transferLifetime        = 5 * time.Minute
	transferPrefix          = "gasset.framework.transfer."
)

type transferBroker struct {
	session        *library.Session
	files          *library.Files
	stateDirectory string
	settings       *transferSettings
	recoveryMu     sync.Mutex
	recovering     map[string]bool
	stageDirectory string
	active         chan struct{}
	mu             sync.Mutex
	entries        map[string]*transferLease
	closed         bool
}

type transferLease struct {
	mu            sync.Mutex
	touched       time.Time
	completed     atomic.Int64
	source        *library.TransferSource
	target        library.ImportTarget
	stage         string
	size          int64
	charge        int64
	policy        library.TransferPolicy
	digest        string
	offset        int64
	keepBoth      bool
	directory     string
	rootID        string
	downloadTree  bool
	uploadTree    bool
	receipt       *uploadReceipt
	receiptErr    error
	batchTargets  map[string]sftpBatchTarget
	targetDigest  string
	closed        bool
	sftp          *sftpTransfer
	sealedSFTP    bool
	recovery      *sftpRecoveryRecord
	recoveryPath  string
	resumeMembers []sftpBatchUploadMember
	readProofs    []sftpReadProof
}

type downloadRequest struct {
	Root string `json:"root_id"`
	Path string `json:"path"`
}

type downloadReceipt struct {
	ID     string `json:"transfer_id"`
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type transferID struct {
	ID string `json:"transfer_id"`
}

type readTransferRequest struct {
	transferID
	Offset int64 `json:"offset"`
	Limit  int   `json:"limit"`
}

type readTransferReceipt struct {
	Data       string `json:"data"`
	NextOffset int64  `json:"next_offset"`
	End        bool   `json:"end"`
}

type beginUploadRequest struct {
	Root              string `json:"root_id"`
	Directory         string `json:"directory"`
	Name              string `json:"name"`
	Bytes             int64  `json:"bytes"`
	SHA256            string `json:"sha256"`
	KeepBoth          bool   `json:"keep_both,omitempty"`
	DirectoryIdentity string `json:"directory_identity,omitempty" jsonschema:"expected physical destination identity from sftp_directory_identity"`
}

type writeTransferRequest struct {
	transferID
	Offset int64  `json:"offset"`
	Data   string `json:"data"`
}

type uploadProgress struct {
	ID         string `json:"transfer_id"`
	NextOffset int64  `json:"next_offset"`
}

type uploadReceipt struct {
	Name               string            `json:"name"`
	Path               string            `json:"path"`
	Bytes              int64             `json:"bytes"`
	SHA256             string            `json:"sha256"`
	Batch              *sftpBatchResult  `json:"batch,omitempty"`
	OperationID        library.UndoToken `json:"operation_id,omitempty"`
	UndoToken          library.UndoToken `json:"undo_token,omitempty"`
	PublicationPending bool              `json:"publication_pending,omitempty"`
}

var errInvalidLease = errors.New("stale_handle")

func newTransferBroker(session *library.Session, files *library.Files, stateDirectory string) *transferBroker {
	return &transferBroker{session: session, files: files, stateDirectory: stateDirectory,
		active: make(chan struct{}, 2), entries: make(map[string]*transferLease), recovering: make(map[string]bool)}
}

func (b *transferBroker) start(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.mu.Lock()
			entries := maps.Clone(b.entries)
			b.mu.Unlock()
			for id, lease := range entries {
				if lease.mu.TryLock() {
					var discard bool
					if lease.closed || time.Since(lease.touched) > transferLifetime {
						discard = lease.discard() == nil
					} else if lease.receipt != nil && lease.stage != "" {
						lease.finishUpload()
					}
					lease.mu.Unlock()
					if discard {
						b.forget(id, lease)
					}
				}
			}
		}
	}
}

func (b *transferBroker) close() {
	b.mu.Lock()
	b.closed = true
	entries := b.entries
	b.entries = nil
	stageDirectory := b.stageDirectory
	b.stageDirectory = ""
	b.mu.Unlock()
	for _, lease := range entries {
		lease.mu.Lock()
		lease.discard()
		lease.mu.Unlock()
	}
	if stageDirectory != "" {
		_ = os.RemoveAll(stageDirectory)
	}
}

func (l *transferLease) removeStage() error {
	if l.stage != "" {
		if err := os.RemoveAll(filepath.Dir(l.stage)); err != nil {
			return err
		}
		l.stage = ""
	}
	return nil
}

func (l *transferLease) discard() error {
	l.closed = true
	return errors.Join(l.releaseSFTP(), l.removeStage())
}

// finishUpload requires the lease mutex. A failed removal keeps its budget
// reserved until the stage can be removed. Admission reads the marker without
// taking a lease mutex, allowing the receipt to be cached during commit.
func (l *transferLease) finishUpload() {
	if l.completed.Load() == 0 && l.releaseSFTP() == nil && l.removeStage() == nil {
		l.completed.Store(time.Now().UnixNano())
	}
}

func (b *transferBroker) save(l *transferLease) (string, error) {
	return b.saveTransfer(rand.Text(), l)
}

func (b *transferBroker) saveTransfer(id string, l *transferLease) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.entries[id] != nil {
		return "", errors.New("too many active transfers")
	}
	policy := b.settings.policy()
	remaining := 4 * max(policy.FileMaxBytes, policy.ArchiveMaxBytes, transferMaxBytes)
	active := 0
	var oldestID string
	var oldest int64
	for id, entry := range b.entries {
		done := entry.completed.Load()
		if done == 0 {
			active++
			remaining -= entry.charge
		} else if oldestID == "" || done < oldest {
			oldestID, oldest = id, done
		}
	}
	if active >= transferMaxActive {
		return "", errors.New("too many active transfers")
	}
	if l.charge > 0 && remaining < l.charge {
		return "", errors.New("transfer staging budget is exhausted")
	}
	if len(b.entries) >= transferMaxLeases {
		delete(b.entries, oldestID)
	}
	l.touched = time.Now()
	b.entries[id] = l
	return id, nil
}

func (b *transferBroker) get(id string) (*transferLease, error) {
	b.mu.Lock()
	l := b.entries[id]
	b.mu.Unlock()
	if l == nil {
		return nil, errInvalidLease
	}
	l.mu.Lock()
	if l.closed || time.Since(l.touched) > transferLifetime {
		l.mu.Unlock()
		return nil, errInvalidLease
	}
	l.touched = time.Now()
	return l, nil
}

func (b *transferBroker) cancel(id string) bool {
	b.mu.Lock()
	l := b.entries[id]
	b.mu.Unlock()
	if l == nil {
		return false
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return false
	}
	err := l.discard()
	if err == nil && l.recoveryPath != "" {
		err = os.RemoveAll(l.recoveryPath)
	}
	l.mu.Unlock()
	if err == nil {
		b.forget(id, l)
	}
	return err == nil
}

func (b *transferBroker) forget(id string, lease *transferLease) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries[id] == lease {
		delete(b.entries, id)
	}
}

func (b *transferBroker) take(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case b.active <- struct{}{}:
		return nil
	default:
		return errors.New("workspace is busy processing transfers")
	}
}

func (b *transferBroker) permits(rootID, relative string) bool {
	return permitsRemotePath(b.session.Workspace, b.stateDirectory, rootID, relative)
}

func permitsRemotePath(workspace library.Workspace, stateDirectory, rootID, relative string) bool {
	if !library.ValidTransferPath(relative) {
		return false
	}
	root, ok := mountedRoot(workspace, rootID)
	if !ok {
		return false
	}
	// Prevent exporting application settings when a broad mount includes state.
	state, err := filepath.Abs(stateDirectory)
	if err != nil {
		return false
	}
	selected := filepath.Join(root.Path, filepath.FromSlash(relative))
	canon, err := filepath.Rel(state, selected)
	return err != nil || !filepath.IsLocal(canon)
}

func (b *transferBroker) download(ctx context.Context, req downloadRequest) (downloadReceipt, error) {
	return b.prepareDownload(ctx, req, false)
}

func (b *transferBroker) prepareDownload(ctx context.Context, req downloadRequest, snapshot bool) (downloadReceipt, error) {
	if !b.permits(req.Root, req.Path) {
		return downloadReceipt{}, errors.New("permission_denied")
	}
	if err := b.take(ctx); err != nil {
		return downloadReceipt{}, err
	}
	defer func() { <-b.active }()
	policy, _ := library.ActiveTransferPolicy(ctx)
	source, err := b.session.CaptureTransferSource(ctx, req.Root, req.Path, policy.FileMaxBytes)
	if err != nil {
		return downloadReceipt{}, err
	}
	digest, err := source.SHA256(ctx)
	if err != nil {
		return downloadReceipt{}, err
	}
	lease := &transferLease{source: &source, size: source.Size(), policy: policy, rootID: req.Root, directory: req.Path}
	if snapshot {
		lease.charge = source.Size()
	}
	id, err := b.save(lease)
	if err != nil {
		return downloadReceipt{}, err
	}
	return downloadReceipt{id, source.Name(), source.Size(), digest}, nil
}

func (b *transferBroker) read(ctx context.Context, req readTransferRequest) (readTransferReceipt, error) {
	l, err := b.get(req.ID)
	if err != nil {
		return readTransferReceipt{}, err
	}
	defer l.mu.Unlock()
	if l.sftp != nil || l.source == nil && !l.downloadTree || req.Limit < 1 || req.Limit > transferChunk || req.Offset < 0 || req.Offset > l.size {
		return readTransferReceipt{}, errors.New("invalid download range")
	}
	count := min(int64(req.Limit), l.size-req.Offset)
	body := make([]byte, count)
	if err := l.readRange(ctx, req.Offset, body); err != nil {
		return readTransferReceipt{}, err
	}
	next := req.Offset + count
	return readTransferReceipt{base64.StdEncoding.EncodeToString(body), next, next == l.size}, nil
}

func (b *transferBroker) createStage(name string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", errInvalidLease
	}
	var err error
	if b.stageDirectory == "" {
		b.stageDirectory, err = os.MkdirTemp(b.stateDirectory, ".gasset-transfers-")
		if err != nil {
			return "", err
		}
	}
	dir, err := os.MkdirTemp(b.stageDirectory, "upload-")
	if err != nil {
		return "", err
	}
	stage := filepath.Join(dir, name)
	file, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		err = file.Close()
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return stage, nil
}

func (b *transferBroker) upload(ctx context.Context, req beginUploadRequest, tree bool) (uploadProgress, error) {
	return b.beginUpload(ctx, req, tree, nil, "", nil)
}

func (b *transferBroker) beginUpload(ctx context.Context, req beginUploadRequest, tree bool, batchTargets map[string]sftpBatchTarget,
	targetDigest string, members []sftpBatchUploadMember) (uploadProgress, error) {
	if !b.permits(req.Root, req.Directory) || !b.permits(req.Root, filepath.ToSlash(filepath.Join(req.Directory, req.Name))) {
		return uploadProgress{}, errors.New("permission_denied")
	}
	policy, _ := library.ActiveTransferPolicy(ctx)
	digest, err := hex.DecodeString(req.SHA256)
	if err != nil || len(digest) != sha256.Size || req.SHA256 != strings.ToLower(req.SHA256) ||
		req.Bytes < 0 || req.Bytes > policy.PayloadLimit(tree) || tree && req.Bytes < 1024 ||
		!library.ValidName(req.Name) || !library.ValidTransferPath(req.Name) {
		return uploadProgress{}, errors.New("invalid upload name, digest, or size")
	}
	target, err := b.session.CaptureTransferTarget(ctx, req.Root, req.Directory)
	if err != nil {
		return uploadProgress{}, err
	}
	if req.DirectoryIdentity != "" {
		observed, err := target.StableIdentity()
		if err != nil || observed != req.DirectoryIdentity {
			return uploadProgress{}, library.ErrSourceRevision
		}
	}
	stage, err := b.createStage(req.Name)
	if err != nil {
		return uploadProgress{}, err
	}
	l := &transferLease{target: target, stage: stage, size: req.Bytes, charge: req.Bytes, digest: req.SHA256,
		keepBoth: req.KeepBoth, directory: req.Directory, rootID: req.Root, uploadTree: tree, batchTargets: batchTargets,
		targetDigest: targetDigest, policy: policy, resumeMembers: members}
	id, err := b.save(l)
	if err != nil {
		l.discard()
		return uploadProgress{}, err
	}
	return uploadProgress{ID: id}, nil
}

func (b *transferBroker) write(ctx context.Context, req writeTransferRequest) (uploadProgress, error) {
	l, err := b.get(req.ID)
	if err != nil {
		return uploadProgress{}, err
	}
	defer l.mu.Unlock()
	if l.sftp != nil || l.source != nil || l.downloadTree || l.receipt != nil || l.stage == "" || req.Offset < 0 || req.Offset > l.offset ||
		len(req.Data) > base64.StdEncoding.EncodedLen(transferChunk) {
		return uploadProgress{}, errors.New("invalid upload range")
	}
	body, err := base64.StdEncoding.Strict().DecodeString(req.Data)
	if err != nil || len(body) == 0 || len(body) > transferChunk || int64(len(body)) > l.size-req.Offset {
		return uploadProgress{}, errors.New("invalid upload chunk")
	}
	if err := ctx.Err(); err != nil {
		return uploadProgress{}, err
	}
	file, err := os.OpenFile(l.stage, os.O_RDWR, 0)
	if err != nil {
		return uploadProgress{}, err
	}
	defer file.Close()
	if req.Offset < l.offset {
		if int64(len(body)) > l.offset-req.Offset {
			return uploadProgress{}, errors.New("upload offset changed")
		}
		previous := make([]byte, len(body))
		if _, err := file.ReadAt(previous, req.Offset); err != nil {
			return uploadProgress{}, err
		}
		if !bytes.Equal(previous, body) {
			return uploadProgress{}, errors.New("upload chunk differs from previously accepted data")
		}
		return uploadProgress{req.ID, l.offset}, nil
	}
	if _, err := file.WriteAt(body, l.offset); err != nil {
		_ = file.Truncate(l.offset)
		return uploadProgress{}, err
	}
	l.offset += int64(len(body))
	return uploadProgress{req.ID, l.offset}, nil
}

func (b *transferBroker) commit(ctx context.Context, id string) (uploadReceipt, error) {
	l, err := b.get(id)
	if err != nil {
		return uploadReceipt{}, err
	}
	defer l.mu.Unlock()
	if l.policy.FileMaxBytes != 0 {
		ctx = library.WithTransferPolicy(ctx, l.policy)
	}
	if l.receipt != nil {
		l.finishUpload()
		return *l.receipt, l.receiptErr
	}
	if l.sftp != nil && !l.sealedSFTP || l.source != nil || l.downloadTree || l.stage == "" || l.size != l.offset {
		return uploadReceipt{}, errors.New("upload is incomplete")
	}
	if err := b.take(ctx); err != nil {
		return uploadReceipt{}, err
	}
	defer func() { <-b.active }()
	file, err := os.OpenFile(l.stage, os.O_RDWR, 0)
	if err != nil {
		return uploadReceipt{}, err
	}
	defer file.Close()
	if err := file.Sync(); err != nil {
		return uploadReceipt{}, err
	}
	digest := sha256.New()
	buffer := make([]byte, transferChunk)
	var count int64
	for count < l.size {
		if err := ctx.Err(); err != nil {
			return uploadReceipt{}, err
		}
		chunk := buffer[:min(int64(len(buffer)), l.size-count)]
		n, err := io.ReadFull(file, chunk)
		if err != nil {
			return uploadReceipt{}, err
		}
		digest.Write(chunk)
		count += int64(n)
	}
	if hex.EncodeToString(digest.Sum(nil)) != l.digest {
		return uploadReceipt{}, errors.New("upload digest does not match")
	}
	if l.sftp != nil && l.sftp.batch {
		return b.publishSFTPBatch(ctx, l, file)
	}
	source, cleanup, err := l.uploadSource(ctx, file)
	if err != nil {
		return uploadReceipt{}, err
	}
	defer cleanup()
	if err := file.Close(); err != nil {
		return uploadReceipt{}, err
	}
	var result library.Receipt
	if l.targetDigest != "" {
		result, err = b.files.ReplaceTransfer(ctx, source, l.target, l.targetDigest, l.digest, id)
	} else {
		result, err = b.files.Import(ctx, source, l.target, l.keepBoth)
	}
	if err != nil && result.Path == "" {
		return uploadReceipt{}, err
	}
	name := filepath.Base(result.Path)
	receipt := uploadReceipt{Name: name, Path: filepath.ToSlash(filepath.Join(l.directory, name)),
		Bytes: l.size, SHA256: l.digest, OperationID: result.OperationID, PublicationPending: result.PublicationPending}
	if receipt.OperationID != "" {
		receipt.UndoToken = result.UndoToken
	}
	// A published file must never be copied again by this transfer lease,
	// even if syncing its directory or receipt returned a partial failure.
	l.receipt, l.receiptErr = &receipt, err
	l.finishUpload()
	b.session.Refresh()
	return receipt, err
}

func registerTransfers(server *mcp.Server, b *transferBroker, identity remoteIdentity, writes bool) {
	transferTool(server, identity, "download_begin", "Open a revision-pinned binary download in the granted workspace.", b.download)
	transferTool(server, identity, "download_tree_begin", "Snapshot a directory as a bounded TAR download.", b.downloadDirectory)
	transferTool(server, identity, "download_read", "Read a bounded binary chunk.", b.read)
	transferTool(server, identity, "cancel", "Cancel and release a workspace transfer.", func(_ context.Context, req transferID) (map[string]bool, error) {
		return map[string]bool{"canceled": b.cancel(req.ID)}, nil
	})
	if writes {
		transferTool(server, identity, "upload_begin", "Create a private stage for a new regular file.",
			func(ctx context.Context, req beginUploadRequest) (uploadProgress, error) {
				return b.upload(ctx, req, false)
			})
		transferTool(server, identity, "upload_tree_begin", "Create a private stage for a directory TAR archive.",
			func(ctx context.Context, req beginUploadRequest) (uploadProgress, error) {
				return b.upload(ctx, req, true)
			})
		transferTool(server, identity, "upload_write", "Write the next bounded chunk to a private stage.", b.write)
		transferTool(server, identity, "upload_commit", "Verify the digest and publish through the workspace file service.",
			func(ctx context.Context, req transferID) (uploadReceipt, error) { return b.commit(ctx, req.ID) })
	}
}
