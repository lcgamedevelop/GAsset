package library

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	TransferTreeMaxBytes   int64 = 1 << 30
	TransferTreeMaxEntries       = 100000
	transferTreeMaxDepth         = 128
	transferTreePathBytes        = 16 << 20
)

type transferTreeBudget struct {
	entries   int
	pathBytes int
	bytes     int64
	policy    TransferPolicy
}

var ErrTransferTreeBudget = errors.New("directory exceeds the transfer archive budget")

func (b *transferTreeBudget) add(name string, size int64) error {
	if !ValidTransferPath(name) || name == "" || strings.Count(name, "/") >= transferTreeMaxDepth {
		return errors.New("invalid transfer archive entry path")
	}
	b.entries++
	b.pathBytes += len(name)
	if b.entries > TransferTreeMaxEntries || b.pathBytes > transferTreePathBytes ||
		size < 0 || size > b.policy.FileMaxBytes || size > b.policy.ArchiveMaxBytes-b.bytes {
		return ErrTransferTreeBudget
	}
	b.bytes += size
	return nil
}

type transferTreeOutput struct {
	target    io.Writer
	remaining int64
}

func LimitTransferArchive(output io.Writer, bytes int64) io.Writer {
	return &transferTreeOutput{target: output, remaining: bytes}
}

func (w *transferTreeOutput) Write(body []byte) (int, error) {
	if int64(len(body)) > w.remaining {
		return 0, ErrTransferTreeBudget
	}
	n, err := w.target.Write(body)
	w.remaining -= int64(n)
	return n, err
}

func (s *Session) CaptureTransferTree(ctx context.Context, rootID, relative string) (ImportSource, error) {
	if relative == "" || !ValidTransferPath(relative) {
		return ImportSource{}, errors.New("invalid transfer source path")
	}
	folder, err := s.ResolveFolder(ctx, rootID, relative)
	if err != nil {
		return ImportSource{}, err
	}
	for _, root := range s.Workspace.Roots {
		if root.ID == folder.RootID {
			source, err := CaptureImportSource(filepath.Join(root.Path, filepath.FromSlash(folder.Relative)))
			if err != nil {
				return ImportSource{}, err
			}
			if !source.IsDirectory() {
				return ImportSource{}, ErrSourceRevision
			}
			source.session = s
			return source, nil
		}
	}
	return ImportSource{}, errors.New("root is outside the granted workspace")
}

// WriteTreeArchive writes a stable selection as a bounded regular-file and directory TAR.
func (source ImportSource) WriteTreeArchive(ctx context.Context, out io.Writer, allow func(string) bool) error {
	if !source.IsDirectory() {
		return errors.New("select a directory")
	}
	if source.session != nil {
		if err := source.session.Context.Err(); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkedIdentity(root, ".", source.parent.info, false); err != nil {
		return err
	}
	directory, err := root.OpenRoot(source.Name())
	if err != nil {
		return err
	}
	defer directory.Close()
	policy, _ := ActiveTransferPolicy(ctx)
	writer := tar.NewWriter(LimitTransferArchive(out, policy.ArchiveMaxBytes))
	snapshot := transferTreeWriter{writer: writer, allow: allow, budget: transferTreeBudget{policy: policy}}
	if err := snapshot.writeDirectory(ctx, directory, "", source.info); err != nil {
		return err
	}
	for _, item := range snapshot.items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkedIdentity(directory, filepath.FromSlash(item.path), item.info, true); err != nil {
			return ErrSourceRevision
		}
	}
	if err := checkedIdentity(root, source.Name(), source.info, true); err != nil {
		return ErrSourceRevision
	}
	if source.session != nil {
		if err := source.session.Context.Err(); err != nil {
			return err
		}
	}
	return writer.Close()
}

type transferTreeItem struct {
	path string
	info fs.FileInfo
}

type transferTreeWriter struct {
	writer *tar.Writer
	allow  func(string) bool
	budget transferTreeBudget
	items  []transferTreeItem
}

func (w *transferTreeWriter) writeDirectory(ctx context.Context, directory *os.Root, prefix string, observed fs.FileInfo) error {
	if err := checkedIdentity(directory, ".", observed, true); err != nil {
		return ErrSourceRevision
	}
	entries, err := directory.Open(".")
	if err != nil {
		return err
	}
	defer entries.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, err := entries.ReadDir(128)
		for _, entry := range batch {
			relative := path.Join(prefix, entry.Name())
			if protectedTransferComponent(entry.Name()) {
				continue
			}
			if !ValidTransferPath(relative) {
				return errors.New("directory contains a file name outside the transfer format")
			}
			if w.allow != nil && !w.allow(relative) {
				continue
			}
			if err := w.writeEntry(ctx, directory, relative, entry.Name()); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := checkedIdentity(directory, ".", observed, true); err != nil {
		return ErrSourceRevision
	}
	return nil
}

func (w *transferTreeWriter) writeEntry(ctx context.Context, parent *os.Root, relative, name string) error {
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	header := &tar.Header{Name: relative, Mode: 0600, Typeflag: tar.TypeReg, Size: info.Size(), ModTime: info.ModTime(), Format: tar.FormatPAX}
	if info.IsDir() {
		header.Name += "/"
		header.Mode, header.Typeflag, header.Size = 0700, tar.TypeDir, 0
	} else if !info.Mode().IsRegular() {
		return errors.New("directory contains an unsupported link or file")
	}
	if err := w.budget.add(relative, header.Size); err != nil {
		return err
	}
	if err := w.writer.WriteHeader(header); err != nil {
		return err
	}
	w.items = append(w.items, transferTreeItem{relative, info})
	if info.IsDir() {
		child, err := parent.OpenRoot(name)
		if err != nil {
			return err
		}
		defer child.Close()
		return w.writeDirectory(ctx, child, relative, info)
	}
	file, err := parent.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !sameSource(info, actual) {
		return ErrSourceRevision
	}
	if _, err := io.CopyN(w.writer, cancelReader{ctx: ctx, source: file}, info.Size()); err != nil {
		return err
	}
	return checkedIdentity(parent, name, info, true)
}

// ExtractTransferTree restores a transfer archive into an empty, private directory.
func ExtractTransferTree(ctx context.Context, stream io.Reader, target *os.Root) error {
	policy, _ := ActiveTransferPolicy(ctx)
	budget := transferTreeBudget{policy: policy}
	reader := tar.NewReader(cancelReader{ctx: ctx, source: stream})
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		directory := entry.Typeflag == tar.TypeDir
		name := entry.Name
		if directory {
			name = strings.TrimSuffix(name, "/")
		}
		if err := budget.add(name, entry.Size); err != nil {
			return err
		}
		native := filepath.FromSlash(name)
		switch {
		case directory && entry.Size == 0:
			err = target.Mkdir(native, 0700)
		case entry.Typeflag == tar.TypeReg:
			err = extractTransferFile(ctx, reader, target, native, entry.Size)
		default:
			return errors.New("archive contains an unsupported link or file")
		}
		if err != nil {
			return err
		}
	}
}

func extractTransferFile(ctx context.Context, reader io.Reader, target *os.Root, name string, size int64) error {
	file, err := target.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(file, reader, size)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}
