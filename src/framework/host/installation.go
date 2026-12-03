package host

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Installation identifies the executable shared by desktop and headless profiles.
type Installation struct {
	executable string
	identity   os.FileInfo
	lockDir    string
	bundle     string
}

func inspectInstallation(executable, cache string) (*Installation, error) {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	pathKey := resolved
	if runtime.GOOS == "windows" {
		pathKey = strings.ToLower(pathKey)
	}
	installation := &Installation{
		executable: resolved,
		lockDir:    filepath.Join(cache, "GAsset", "update-locks", fmt.Sprintf("%x", sha256.Sum256([]byte(pathKey)))),
	}
	if runtime.GOOS == "darwin" {
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(resolved)))
		if strings.HasSuffix(bundle, ".app") {
			installation.bundle = bundle
		}
	}
	lock, err := acquireDirectoryLock(installation.lockDir, false)
	if err != nil {
		return nil, fmt.Errorf("lock the running installation: %w", err)
	}
	defer lock.Close()
	if err := installation.checkBundleStage(); err != nil {
		return nil, err
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	// Stat the open handle so Windows records the identity before replacement.
	identity, statErr := file.Stat()
	if err := errors.Join(statErr, file.Close()); err != nil {
		return nil, err
	}
	installation.identity = identity
	return installation, nil
}

func (i *Installation) Executable() string {
	return i.executable
}

func IdentifyInstallation(executable string) (*Installation, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return inspectInstallation(executable, cache)
}

// WithCurrentRead prevents serving files from a replacement installation.
func (i *Installation) WithCurrentRead(read func() error) error {
	lock, err := i.lock(false)
	if err != nil {
		return err
	}
	defer lock.Close()
	return read()
}

// Install holds the exclusive replacement lock until failure or the caller's exit.
func (i *Installation) Install(replace func() error) (*os.File, error) {
	lock, err := i.lock(true)
	if err != nil {
		return nil, err
	}
	if err := replace(); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func (i *Installation) lock(exclusive bool) (*os.File, error) {
	lock, err := acquireDirectoryLock(i.lockDir, exclusive)
	if err != nil {
		return nil, fmt.Errorf("lock the application installation: %w", err)
	}
	err = i.checkBundleStage()
	if err == nil {
		if current, statErr := os.Stat(i.executable); statErr != nil || !os.SameFile(i.identity, current) {
			err = errors.New("the installed executable changed; reopen GAsset")
		}
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func (i *Installation) checkBundleStage() error {
	if i.bundle == "" {
		return nil
	}
	directory := filepath.Dir(i.bundle)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	// MyGo v0.10.0 stages a bundle under work/app before starting its
	// post-exit helper. The old process's lock can release before the swap.
	prefix := "." + filepath.Base(i.bundle) + ".update-"
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		stage := filepath.Join(directory, entry.Name())
		bundles, err := os.ReadDir(filepath.Join(stage, "app"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, bundle := range bundles {
			if bundle.IsDir() && strings.HasSuffix(bundle.Name(), ".app") {
				return fmt.Errorf("a staged macOS update is present in %s", stage)
			}
		}
	}
	return nil
}
