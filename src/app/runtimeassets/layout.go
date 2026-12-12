package runtimeassets

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
)

type Layout struct {
	Installation *host.Installation
	Packages     bundles.Source
	Protected    []string
	files        installFiles
	native       runtimeIndex
}

func Open(executable string) (*Layout, error) {
	installation, err := host.IdentifyInstallation(executable)
	if err != nil {
		return nil, err
	}
	root := filepath.Dir(installation.Executable())
	var bundle string
	if runtime.GOOS == "darwin" && filepath.Base(root) == "MacOS" {
		candidate := filepath.Dir(filepath.Dir(root))
		if strings.HasSuffix(candidate, ".app") {
			bundle = candidate
			root = filepath.Dir(bundle)
		}
	}
	channel := "stable"
	if !mygo.App.IsPackaged() && bundle == "" {
		root, err = assets.DevelopmentInstall()
		if err != nil {
			return nil, err
		}
	} else if strings.HasSuffix(mygo.App.Name(), " Dev") {
		channel = "development"
	}
	layout := &Layout{Installation: installation, files: installFiles{root: root, installation: installation}}
	for _, name := range []string{"runtime", "assets", "plugins"} {
		layout.Protected = append(layout.Protected, filepath.Join(root, name))
	}
	layout.Protected = append(layout.Protected, installation.Executable())
	if bundle != "" {
		layout.Protected = append(layout.Protected, bundle)
	}
	layout.Packages, err = bundles.Open(layout.files, assets.Target(), channel)
	if err != nil {
		return nil, fmt.Errorf("read %s installation in %s: %w", assets.Target(), root, err)
	}
	data, err := fs.ReadFile(layout.files, "runtime/runtime.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &layout.native); err != nil {
		return nil, fmt.Errorf("read runtime index in %s: %w", root, err)
	}
	if layout.native.LayoutVersion != 1 || layout.native.Target != assets.Target() || layout.native.Channel != channel {
		return nil, fmt.Errorf("%s is incompatible with the %s %s installation", filepath.Join(root, "runtime", "runtime.json"), channel, assets.Target())
	}
	if err := layout.checkAssets(); err != nil {
		return nil, err
	}
	if err := layout.prepareSQLite(); err != nil {
		return nil, err
	}
	appAssets, err := fs.Sub(layout.files, "assets")
	if err != nil {
		return nil, err
	}
	viewer, err := fs.Sub(appAssets, "viewer")
	if err != nil {
		return nil, err
	}
	assets.Configure(appAssets)
	mygo.SetFrontend(viewer)
	activeLayout.Store(layout)
	return layout, nil
}

func (l *Layout) checkAssets() error {
	return l.Installation.WithCurrentRead(func() error {
		root, err := os.OpenRoot(l.files.root)
		if err != nil {
			return err
		}
		defer root.Close()
		for _, name := range []string{
			"viewer/index.html", "viewer/viewer.js", "viewer/viewer.css", "viewer/preview-inter-regular.ttf",
			"rendering/thumbnail.js", "rendering/artboard/Lucide-CUI.ttf", "rendering/artboard/icon-glyphs.json",
			"export/export.html", "export/export.js", "builtin-palettes.json",
			"locales/settings-en.json", "locales/settings-zh-Hans.json", "locales/surface-en.json", "locales/surface-zh-Hans.json",
		} {
			path := filepath.Join("assets", filepath.FromSlash(name))
			info, err := root.Stat(path)
			if err != nil {
				return fmt.Errorf("read required %s file %s: %w", assets.Target(), filepath.Join(l.files.root, path), err)
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return fmt.Errorf("invalid %s asset %s", assets.Target(), filepath.Join(l.files.root, path))
			}
		}
		return nil
	})
}

type installFiles struct {
	root         string
	installation *host.Installation
}

func (s installFiles) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
		return nil, &fs.PathError{Op: "stat installation file", Path: name, Err: fs.ErrInvalid}
	}
	var info fs.FileInfo
	err := s.installation.WithCurrentRead(func() error {
		root, err := os.OpenRoot(s.root)
		if err != nil {
			return err
		}
		defer root.Close()
		info, err = root.Stat(filepath.FromSlash(name))
		return err
	})
	return info, err
}

func (s installFiles) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
		return nil, &fs.PathError{Op: "open installation file", Path: name, Err: fs.ErrInvalid}
	}
	var result *fileSnapshot
	err := s.installation.WithCurrentRead(func() error {
		root, err := os.OpenRoot(s.root)
		if err != nil {
			return err
		}
		defer root.Close()
		file, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.IsDir() {
			entries, err := file.ReadDir(-1)
			if err != nil {
				return err
			}
			result = &fileSnapshot{Reader: bytes.NewReader(nil), info: info, entries: entries}
			return nil
		}
		limit := int64(64 << 20)
		if strings.HasPrefix(name, "plugins/") {
			limit = bundles.ArchiveLimit
		}
		if !info.Mode().IsRegular() || info.Size() > limit {
			return errors.New("installation file is not a bounded regular file")
		}
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != info.Size() {
			return errors.New("installation file changed during the read")
		}
		result = &fileSnapshot{Reader: bytes.NewReader(data), info: info}
		return nil
	})
	if err != nil {
		return nil, &fs.PathError{Op: "read installation", Path: filepath.Join(s.root, name), Err: err}
	}
	return result, nil
}

type fileSnapshot struct {
	*bytes.Reader
	info    fs.FileInfo
	entries []fs.DirEntry
}

func (f *fileSnapshot) Stat() (fs.FileInfo, error) { return f.info, nil }
func (*fileSnapshot) Close() error                 { return nil }

func (f *fileSnapshot) ReadDir(n int) ([]fs.DirEntry, error) {
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	if n > 0 && len(f.entries) == 0 {
		return nil, io.EOF
	}
	if n <= 0 || n > len(f.entries) {
		n = len(f.entries)
	}
	result := f.entries[:n]
	f.entries = f.entries[n:]
	return result, nil
}
