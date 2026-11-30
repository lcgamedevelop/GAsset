package library

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// TransferChildren pins the immediate children of a granted local directory.
func (source ImportSource) TransferChildren(ctx context.Context) ([]ImportSource, error) {
	if !source.IsDirectory() {
		return nil, errors.New("select a transfer directory")
	}
	parent, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := checkedIdentity(parent, ".", source.parent.info, false); err != nil {
		return nil, err
	}
	if err := checkedIdentity(parent, source.Name(), source.info, true); err != nil {
		return nil, err
	}
	root, err := parent.OpenRoot(source.Name())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	folder := folder{Root: Root{Path: filepath.Join(source.parent.Path, source.Name())}, info: source.info}
	var children []ImportSource
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := directory.ReadDir(128)
		for _, entry := range entries {
			if protectedTransferComponent(entry.Name()) {
				continue
			}
			info, statErr := root.Lstat(entry.Name())
			if statErr != nil {
				return nil, statErr
			}
			if !ValidTransferPath(entry.Name()) || !info.IsDir() && !info.Mode().IsRegular() || len(children) >= TransferTreeMaxEntries {
				return nil, errors.New("directory contains an unsupported transfer entry")
			}
			children = append(children, ImportSource{parent: folder, info: info, session: source.session,
				root: source.root, relative: path.Join(source.relative, entry.Name())})
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := checkedIdentity(parent, source.Name(), source.info, true); err != nil {
		return nil, err
	}
	slices.SortFunc(children, func(a, b ImportSource) int { return strings.Compare(a.Name(), b.Name()) })
	return children, nil
}

// FitsTransferArchive estimates the archive budget using metadata only. The
// archive writer still enforces the exact byte and entry limits.
func (source ImportSource) FitsTransferArchive(ctx context.Context) (bool, error) {
	policy, _ := ActiveTransferPolicy(ctx)
	remaining := policy.ArchiveMaxBytes - 1024
	entries := 0
	var visit func(ImportSource, int) error
	visit = func(directory ImportSource, depth int) error {
		if depth >= transferTreeMaxDepth {
			return ErrTransferTreeBudget
		}
		children, err := directory.TransferChildren(ctx)
		if err != nil {
			return err
		}
		for _, child := range children {
			entries++
			remaining -= 4096
			if !child.IsDirectory() {
				size := child.info.Size()
				if size < 0 || size > remaining || size > policy.FileMaxBytes {
					return ErrTransferTreeBudget
				}
				remaining -= (size + 511) / 512 * 512
			}
			if remaining < 0 || entries > TransferTreeMaxEntries {
				return ErrTransferTreeBudget
			}
			if child.IsDirectory() {
				if err := visit(child, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := visit(source, 0)
	if errors.Is(err, ErrTransferTreeBudget) {
		return false, nil
	}
	return err == nil, err
}

// TransferFingerprint describes file bytes or the relative paths, types, and
// contents of a directory. Timestamps and archive entry order are ignored.
type TransferFingerprint struct {
	Exists    bool   `json:"exists"`
	Directory bool   `json:"directory"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
}

func (source ImportSource) FingerprintTransfer(ctx context.Context, allow func(string) bool) (TransferFingerprint, error) {
	return source.fingerprintTransfer(ctx, allow, nil)
}

// FingerprintTransferTree reports the file proofs included in a directory digest.
func (source ImportSource) FingerprintTransferTree(ctx context.Context, visit func(relative, digest string)) (TransferFingerprint, error) {
	return source.fingerprintTransfer(ctx, nil, visit)
}

func (source ImportSource) fingerprintTransfer(ctx context.Context, allow func(string) bool, visit func(relative, digest string)) (TransferFingerprint, error) {
	if !source.IsDirectory() {
		var result TransferFingerprint
		err := source.ReadRegular(ctx, func(file *os.File, size int64) error {
			digest, err := transferContentDigest(ctx, file, size)
			result = TransferFingerprint{Exists: true, Bytes: size, SHA256: digest}
			return err
		})
		return result, err
	}
	reader, writer := io.Pipe()
	snapshotDone := make(chan error, 1)
	go func() {
		err := source.WriteTreeArchive(ctx, writer, allow)
		_ = writer.CloseWithError(err)
		snapshotDone <- err
	}()
	result, err := fingerprintTransferArchive(ctx, reader, visit)
	_ = reader.Close()
	return result, errors.Join(err, <-snapshotDone)
}

func FingerprintTransferArchive(ctx context.Context, archive io.Reader) (TransferFingerprint, error) {
	return fingerprintTransferArchive(ctx, archive, nil)
}

type transferFingerprintEntry struct {
	name   string
	size   int64
	digest string
}

func fingerprintTransferArchive(ctx context.Context, archive io.Reader, visit func(relative, digest string)) (TransferFingerprint, error) {
	var items []transferFingerprintEntry
	policy, _ := ActiveTransferPolicy(ctx)
	budget := transferTreeBudget{policy: policy}
	reader := tar.NewReader(cancelReader{ctx: ctx, source: archive})
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return TransferFingerprint{}, err
		}
		entry := transferFingerprintEntry{name: header.Name, size: header.Size}
		if err := budget.add(strings.TrimSuffix(entry.name, "/"), entry.size); err != nil {
			return TransferFingerprint{}, err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if entry.size != 0 {
				return TransferFingerprint{}, errors.New("invalid transfer archive directory")
			}
			entry.name = strings.TrimSuffix(entry.name, "/") + "/"
		case tar.TypeReg:
			entry.digest, err = transferContentDigest(ctx, reader, entry.size)
			if err != nil {
				return TransferFingerprint{}, err
			}
		default:
			return TransferFingerprint{}, errors.New("invalid transfer archive entry")
		}
		items = append(items, entry)
	}
	return TransferFingerprint{Exists: true, Directory: true, Bytes: budget.bytes, SHA256: transferFingerprintDigest(items, visit)}, ctx.Err()
}

func transferFingerprintDigest(items []transferFingerprintEntry, visit func(relative, digest string)) string {
	slices.SortFunc(items, func(a, b transferFingerprintEntry) int { return strings.Compare(a.name, b.name) })
	hash := sha256.New()
	for _, entry := range items {
		_, _ = fmt.Fprintf(hash, "%q\x00%d\x00%s\x00", entry.name, entry.size, entry.digest)
		if visit != nil && entry.digest != "" {
			visit(entry.name, entry.digest)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func transferContentDigest(ctx context.Context, file io.Reader, size int64) (string, error) {
	policy, _ := ActiveTransferPolicy(ctx)
	if size < 0 || size > policy.FileMaxBytes {
		return "", errors.New("file exceeds the transfer byte budget")
	}
	hash := sha256.New()
	if _, err := io.CopyN(hash, cancelReader{ctx: ctx, source: file}, size); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), ctx.Err()
}

// FingerprintTransferTarget compares an actual mounted destination, including
// entries that have not reached the resource catalog yet.
func (s *Session) FingerprintTransferTarget(ctx context.Context, rootID, directory, name string, allow func(string) bool) (TransferFingerprint, error) {
	return s.inspectTransferTarget(ctx, rootID, directory, name, false, allow)
}

func (s *Session) InspectTransferTargetKind(ctx context.Context, rootID, directory, name string) (TransferFingerprint, error) {
	return s.inspectTransferTarget(ctx, rootID, directory, name, true, nil)
}

func (s *Session) inspectTransferTarget(ctx context.Context, rootID, directory, name string, metadataOnly bool, allow func(string) bool) (TransferFingerprint, error) {
	if !ValidName(name) || !ValidTransferPath(name) {
		return TransferFingerprint{}, errors.New("invalid transfer item name")
	}
	target, err := s.CaptureTransferTarget(ctx, rootID, directory)
	if err != nil {
		return TransferFingerprint{}, err
	}
	source, err := CaptureImportSource(filepath.Join(target.Path(), name))
	if errors.Is(err, os.ErrNotExist) {
		return TransferFingerprint{}, nil
	}
	if err != nil {
		return TransferFingerprint{}, err
	}
	if !os.SameFile(source.parent.info, target.info) {
		return TransferFingerprint{}, ErrSourceRevision
	}
	if metadataOnly {
		return TransferFingerprint{Exists: true, Directory: source.IsDirectory()}, nil
	}
	return source.FingerprintTransfer(ctx, allow)
}
