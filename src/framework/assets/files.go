package assets

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

type assetRoot struct{ fs.FS }

var installed atomic.Pointer[assetRoot]

// Configure installs the checked asset filesystem for this application process.
func Configure(files fs.FS) { installed.Store(&assetRoot{files}) }

func Target() string { return runtime.GOOS + "-" + runtime.GOARCH }

var DevelopmentInstall = sync.OnceValues(func() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if file, err := os.Stat(filepath.Join(directory, "mygo.json")); err == nil && file.Mode().IsRegular() {
			return filepath.Join(directory, "build", "development-layout", Target()), nil
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", errors.New("development installation is unavailable; prepare the viewer and development layout")
		}
		directory = parent
	}
})

func Files() fs.FS {
	if root := installed.Load(); root != nil {
		return root.FS
	}
	return developmentFiles{}
}

func Read(name string) ([]byte, error) { return fs.ReadFile(Files(), name) }

type developmentFiles struct{}

func (developmentFiles) Open(name string) (fs.File, error) {
	root, err := DevelopmentInstall()
	if err != nil {
		return nil, err
	}
	return os.DirFS(filepath.Join(root, "assets")).Open(name)
}
