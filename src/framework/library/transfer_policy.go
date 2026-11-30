package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const maxTransferPayloadBytes int64 = 1 << 40

// TransferPolicy is the host's policy for a new SFTP transfer or comparison.
// A job retains its own immutable copy through publication or recovery.
type TransferPolicy struct {
	CompressionMinBytes      int64 `json:"compression_min_bytes"`
	SmallFileMaxBytes        int64 `json:"small_file_max_bytes"`
	SmallBatchMinFiles       int   `json:"small_batch_min_files"`
	SmallBatchMaxFiles       int   `json:"small_batch_max_files"`
	CompressionMinSavingsPct int   `json:"compression_min_savings_percent"`
	FileMaxBytes             int64 `json:"file_max_bytes"`
	ArchiveMaxBytes          int64 `json:"archive_max_bytes"`
	ComparisonMaxEntries     int   `json:"comparison_max_entries"`
	CheckpointBytes          int64 `json:"checkpoint_bytes"`
}

func DefaultTransferPolicy() TransferPolicy {
	return TransferPolicy{
		CompressionMinBytes: transferCompressionBytes, SmallFileMaxBytes: TransferSmallFileBytes,
		SmallBatchMinFiles: TransferSmallFileCount, SmallBatchMaxFiles: TransferSmallBatchMax,
		CompressionMinSavingsPct: 5, FileMaxBytes: TransferTreeMaxBytes,
		ArchiveMaxBytes: TransferTreeMaxBytes, ComparisonMaxEntries: 2_000_000, CheckpointBytes: 64 << 20,
	}
}

func (p TransferPolicy) Validate() error {
	if p.FileMaxBytes < 1 || p.FileMaxBytes > maxTransferPayloadBytes ||
		p.ArchiveMaxBytes < 1024 || p.ArchiveMaxBytes > maxTransferPayloadBytes {
		return errors.New("file and archive size limits must fit within 1 TiB")
	}
	if p.SmallFileMaxBytes < 1 || p.SmallFileMaxBytes > p.FileMaxBytes || p.SmallFileMaxBytes > 1<<20 {
		return errors.New("the small-file size must fit within the file limit and 1 MiB")
	}
	if p.SmallBatchMinFiles < 2 || p.SmallBatchMaxFiles < p.SmallBatchMinFiles || p.SmallBatchMaxFiles > 256 {
		return errors.New("enter a small-file batch range from 2 to 256 files")
	}
	if p.CompressionMinBytes < 1 || p.CompressionMinBytes > maxTransferPayloadBytes ||
		p.CompressionMinSavingsPct < 1 || p.CompressionMinSavingsPct > 100 {
		return errors.New("enter a compression size and a savings percentage from 1 to 100")
	}
	if p.ComparisonMaxEntries < 1 || p.ComparisonMaxEntries > 10_000_000 {
		return errors.New("the comparison limit must be from 1 to 10000000 entries")
	}
	if p.CheckpointBytes < 1<<20 || p.CheckpointBytes > 1<<30 {
		return errors.New("the checkpoint interval must be from 1 MiB to 1 GiB")
	}
	return nil
}

func (p TransferPolicy) PayloadLimit(tree bool) int64 {
	if tree {
		return p.ArchiveMaxBytes
	}
	return p.FileMaxBytes
}

func (p TransferPolicy) BatchArchiveLimit() int64 {
	return min(p.ArchiveMaxBytes, int64(p.SmallBatchMaxFiles)*(p.SmallFileMaxBytes+4096)+1024)
}

func (p TransferPolicy) Revision() string {
	body, _ := json.Marshal(p)
	hash := sha256.Sum256(body)
	return hex.EncodeToString(hash[:16])
}

type transferPolicyKey struct{}

func WithTransferPolicy(ctx context.Context, policy TransferPolicy) context.Context {
	return context.WithValue(ctx, transferPolicyKey{}, policy)
}

func ActiveTransferPolicy(ctx context.Context) (TransferPolicy, bool) {
	policy, ok := ctx.Value(transferPolicyKey{}).(TransferPolicy)
	if !ok {
		policy = DefaultTransferPolicy()
	}
	return policy, ok
}
