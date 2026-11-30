package library

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
)

const (
	transferCompressionBytes    = 16 << 20
	TransferSmallFileBytes      = 64 << 10
	TransferSmallFileCount      = 128
	TransferSmallBatchMax       = 256
	TransferSmallBatchPathBytes = 24 << 10
)

// CompressTransfer builds a temporary gzip payload when it meets the active savings threshold.
// A nil file means the caller should transfer the original bytes.
func CompressTransfer(ctx context.Context, source *os.File, size int64, tree bool, directory string) (*os.File, int64, error) {
	policy, _ := ActiveTransferPolicy(ctx)
	if size < policy.CompressionMinBytes {
		if !tree {
			return nil, size, nil
		}
		reader := tar.NewReader(io.NewSectionReader(source, 0, size))
		count := 0
		for count < policy.SmallBatchMinFiles {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			entry, err := reader.Next()
			if errors.Is(err, io.EOF) {
				return nil, size, nil
			}
			if err != nil {
				return nil, 0, err
			}
			if entry.Typeflag == tar.TypeReg && entry.Size <= policy.SmallFileMaxBytes {
				count++
			}
		}
	}
	output, err := os.CreateTemp(directory, ".gasset-transfer-*.gz")
	if err != nil {
		return nil, 0, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = output.Close()
			_ = os.Remove(output.Name())
		}
	}()
	writer, err := gzip.NewWriterLevel(output, gzip.BestSpeed)
	if err != nil {
		return nil, 0, err
	}
	_, copyErr := io.Copy(writer, cancelReader{ctx: ctx, source: io.NewSectionReader(source, 0, size)})
	if err := errors.Join(copyErr, writer.Close(), ctx.Err()); err != nil {
		return nil, 0, err
	}
	info, err := output.Stat()
	if err != nil {
		return nil, 0, err
	}
	if info.Size() >= size || (size-info.Size())*100 < size*int64(policy.CompressionMinSavingsPct) {
		return nil, size, nil
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	keep = true
	return output, info.Size(), nil
}

func CopyTransferPayload(ctx context.Context, destination io.Writer, source io.Reader, size int64, compressed bool) error {
	var archive *gzip.Reader
	var buffered *bufio.Reader
	if compressed {
		buffered = bufio.NewReader(source)
		var err error
		archive, err = gzip.NewReader(buffered)
		if err != nil {
			return err
		}
		defer archive.Close()
		archive.Multistream(false)
		source = archive
	}
	for remaining := size; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		written, err := io.CopyN(destination, source, min(remaining, 1<<20))
		if err != nil {
			return err
		}
		remaining -= written
	}
	if archive != nil {
		var extra [1]byte
		if _, err := io.ReadFull(archive, extra[:]); !errors.Is(err, io.EOF) {
			return errors.New("compressed SFTP payload does not match its declared size or checksum")
		}
		if _, err := buffered.Peek(1); !errors.Is(err, io.EOF) {
			return errors.New("compressed SFTP payload contains trailing bytes")
		}
	}
	return ctx.Err()
}
