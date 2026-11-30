package runtimeassets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ffi"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

//go:embed payload
var payload embed.FS

func Prepare() error {
	filename := "Sqlitecore.dll"
	switch runtime.GOOS {
	case "darwin":
		filename = "libSqlitecore.dylib"
	case "linux":
		filename = "libSqlitecore.so"
	}
	return prepareEmbedded("SQLite", filename, ffi.EnvVar("Sqlitecore"))
}

func PrepareTerminal() error {
	if runtime.GOOS != "windows" {
		return nil
	}
	return prepareEmbedded("Ghostty terminal", "ghostty-vt.dll", "MYGO_GHOSTTY_VT")
}

func prepareEmbedded(name, filename, environment string) error {
	data, err := payload.ReadFile("payload/" + runtime.GOOS + "-" + runtime.GOARCH + "/" + filename)
	if errors.Is(err, fs.ErrNotExist) && !mygo.App.IsPackaged() {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read embedded %s runtime: %w", name, err)
	}
	digest := sha256.Sum256(data)
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	directory := filepath.Join(cache, "GAsset", "runtime", hex.EncodeToString(digest[:]))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	target := filepath.Join(directory, filename)
	valid := func() bool {
		stored, readErr := os.ReadFile(target)
		return readErr == nil && sha256.Sum256(stored) == digest
	}
	if !valid() {
		err := library.ReplaceFile(target, func(file *os.File) error {
			_, err := file.Write(data)
			return err
		})
		if err != nil && !valid() {
			return fmt.Errorf("prepare embedded %s runtime: %w", name, err)
		}
	}
	return os.Setenv(environment, target)
}
