package runtimeassets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo/ffi"
	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type nativeFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

type runtimeIndex struct {
	LayoutVersion int                   `json:"layout_version"`
	Target        string                `json:"target"`
	Channel       string                `json:"channel"`
	Files         map[string]nativeFile `json:"files"`
}

var activeLayout atomic.Pointer[Layout]

func (l *Layout) prepareSQLite() error {
	return l.loadNative("sqlite", ffi.EnvVar("Sqlitecore"), sqlite.Load)
}

func PrepareTerminal() error {
	if layout := activeLayout.Load(); layout != nil {
		return layout.loadNative("terminal", "MYGO_GHOSTTY_VT", terminal.Load)
	}
	return nil
}

func (l *Layout) loadNative(id, environment string, load func() error) error {
	spec, ok := l.native.Files[id]
	digestBytes, digestErr := hex.DecodeString(spec.SHA256)
	if !ok || !library.ValidName(spec.Name) || digestErr != nil || len(digestBytes) != sha256.Size {
		return fmt.Errorf("invalid %s entry in %s for %s", id, filepath.Join(l.files.root, "runtime", "runtime.json"), assets.Target())
	}
	relative := "runtime/" + spec.Name
	path := filepath.Join(l.files.root, filepath.FromSlash(relative))
	return l.Installation.WithCurrentRead(func() error {
		data, err := fs.ReadFile(l.files, relative)
		if err != nil {
			return fmt.Errorf("required %s library for %s: %w", id, assets.Target(), err)
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != spec.SHA256 {
			return fmt.Errorf("library %s does not match the %s runtime digest", path, assets.Target())
		}
		loadPath := path
		if runtime.GOOS == "windows" {
			loadPath, err = cachedNativeLibrary(spec, data, digest)
			if err != nil {
				return fmt.Errorf("prepare %s: %w", path, err)
			}
		}
		if err := os.Setenv(environment, loadPath); err != nil {
			return err
		}
		if err := load(); err != nil {
			return fmt.Errorf("load %s library %s for %s: %w", id, path, assets.Target(), err)
		}
		return nil
	})
}

func cachedNativeLibrary(spec nativeFile, data []byte, digest [sha256.Size]byte) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	directory := filepath.Join(cache, "GAsset", "runtime", spec.SHA256)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(directory, spec.Name)
	valid := func() bool {
		stored, err := os.ReadFile(target)
		return err == nil && sha256.Sum256(stored) == digest
	}
	if !valid() {
		err = library.ReplaceFile(target, func(file *os.File) error {
			_, err := file.Write(data)
			return err
		})
		if err != nil && !valid() {
			return "", err
		}
	}
	return target, nil
}
