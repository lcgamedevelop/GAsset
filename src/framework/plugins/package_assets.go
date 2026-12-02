package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/media"
)

func (pkg Package) Localized(locale, key, fallback string) string {
	if value := pkg.locales[locale][key]; value != "" {
		return value
	}
	if value := pkg.locales["en"][key]; value != "" {
		return value
	}
	return fallback
}

func (pkg Package) NavigationIcon() (media.IconArtwork, bool) {
	return pkg.icon, pkg.icon.SVG != nil || pkg.icon.Bitmap != nil
}

func readPackagePresentation(ctx context.Context, files fs.FS, pkg *Package) error {
	icons, err := readResourceIcons(ctx, files, pkg.Types, true)
	if err != nil {
		return err
	}
	pkg.resourceIcons = icons
	if pkg.Icon != "" {
		pkg.icon, err = readResourceIcon(files, pkg.Icon)
		if err != nil {
			return err
		}
	}
	pkg.locales = make(map[string]map[string]string, len(pkg.Locales))
	for locale, name := range pkg.Locales {
		if !safeZIPPath(name) || !fs.ValidPath(name) || len(locale) > 32 || locale == "" {
			return errors.New("invalid plugin locale declaration")
		}
		info, err := fs.Stat(files, name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
			return errors.New("plugin translation must be a bounded regular file")
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		var labels map[string]string
		if err := json.Unmarshal(data, &labels); err != nil {
			return err
		}
		for key, label := range labels {
			if key == "" || len(key) > 128 || len(label) > 1024 || strings.TrimSpace(label) == "" {
				return errors.New("invalid plugin translation")
			}
		}
		pkg.locales[locale] = labels
	}
	return nil
}

func (h *Host) readPackageAssets(files fs.FS, pkg *Package) error {
	if err := readPackagePresentation(h.ctx, files, pkg); err != nil {
		return err
	}
	entries := append([]string{pkg.Executables[platform()]}, pkg.RuntimeFiles...)
	hash := sha256.New()
	for _, name := range entries {
		if err := h.ctx.Err(); err != nil {
			return err
		}
		if !safeZIPPath(name) || !fs.ValidPath(name) {
			return errors.New("invalid runtime file path")
		}
		info, err := fs.Stat(files, name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > packageLimit {
			return fmt.Errorf("plugin runtime file %q is unavailable", name)
		}
		file, err := files.Open(name)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", name, info.Size())
		size, err := io.Copy(hash, io.LimitReader(file, packageLimit+1))
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		if size != info.Size() {
			return errors.New("plugin runtime file changed during validation")
		}
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if pkg.RenderDigest != "" && pkg.RenderDigest != digest {
		return errors.New("installed plugin runtime files changed")
	}
	pkg.RenderDigest = digest
	return nil
}

func (h *Host) loadInstalled(pkg *Package) error {
	if !validID(pkg.ID) || !validID(strings.ToLower(pkg.InstallationID)) || pkg.InstallationID == "" {
		return errors.New("invalid plugin installation identity")
	}
	relative := filepath.Join(pkg.ID, pkg.InstallationID)
	if pkg.Source != filepath.Join(h.directory, relative) {
		return errors.New("plugin installation is outside the provider store")
	}
	store, err := os.OpenRoot(h.directory)
	if err != nil {
		return err
	}
	defer store.Close()
	installation, err := store.OpenRoot(relative)
	if err != nil {
		return err
	}
	defer installation.Close()
	return h.readPackageAssets(installation.FS(), pkg)
}
