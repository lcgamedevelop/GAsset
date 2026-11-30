package thumbnails

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const cacheItemLimit = 1 << 20
const cacheItemCount = 4096

func validPixels(pixels []byte, bounds int) bool {
	config, err := png.DecodeConfig(bytes.NewReader(pixels))
	if err != nil || len(pixels) > cacheItemLimit || config.Width <= 0 ||
		config.Height <= 0 || config.Width > bounds || config.Height > bounds {
		return false
	}
	_, err = png.Decode(bytes.NewReader(pixels))
	return err == nil
}

func (s *Service) readCache(ctx context.Context, workspace, name string, generation uint64, bounds int) ([]byte, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.cacheGenerations[workspace] != generation {
		return nil, errors.New("thumbnail cache generation changed")
	}
	directory, err := s.openWorkspaceCache(workspace, false)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	info, err := directory.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > cacheItemLimit {
		return nil, errors.New("thumbnail cache is not a bounded regular file")
	}
	file, err := directory.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("thumbnail cache entry changed")
	}
	pixels, err := io.ReadAll(io.LimitReader(file, cacheItemLimit+1))
	if err != nil || !validPixels(pixels, bounds) {
		return nil, errors.New("thumbnail cache entry is invalid")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	_ = directory.Chtimes(name, now, now)
	return pixels, nil
}

func (s *Service) storeCache(ctx context.Context, workspace, name string, generation uint64, pixels []byte) error {
	quota := s.Policy().QuotaBytes
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.cacheGenerations[workspace] != generation {
		return errors.New("thumbnail cache generation changed")
	}
	directory, err := s.openWorkspaceCache(workspace, true)
	if err != nil {
		return err
	}
	defer directory.Close()
	files, err := cacheFiles(ctx, directory)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(files, func(file fs.FileInfo) bool { return file.Name() == name })
	total := int64(len(pixels))
	for _, file := range files {
		total += file.Size()
	}
	slices.SortStableFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	count := len(files)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if count < cacheItemCount && total <= quota {
			break
		}
		if s.cacheLeases[workspace][file.Name()] > 0 {
			continue
		}
		if err := directory.Remove(file.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		total -= file.Size()
		count--
	}
	if count >= cacheItemCount || total > quota {
		return errors.New("thumbnail exceeds the available cache budget")
	}
	return library.ReplaceRootFileContext(ctx, directory, name, func(file *os.File) error {
		_, err := file.Write(pixels)
		return err
	})
}
