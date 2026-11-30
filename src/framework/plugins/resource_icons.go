package plugins

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

//go:embed resource-icons
var bundledResourceIcons embed.FS

func (h *Host) ResourceIcon(providerID, typeID string) (media.IconArtwork, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, provider := range h.packages {
		if provider.ID == providerID && provider.Enabled {
			icon, found := provider.resourceIcons[typeID]
			return icon, found
		}
	}
	return media.IconArtwork{}, false
}

func readResourceIcons(ctx context.Context, files fs.FS, types []sdk.ResourceType, strict bool) (map[string]media.IconArtwork, error) {
	var icons map[string]media.IconArtwork
	byPath := make(map[string]media.IconArtwork)
	for _, kind := range types {
		if kind.Icon == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		icon, loaded := byPath[kind.Icon]
		if !loaded {
			art, err := readResourceIcon(files, kind.Icon)
			if err != nil {
				if strict {
					return nil, fmt.Errorf("resource type %q icon: %w", kind.ID, err)
				}
				continue
			}
			icon = art
			byPath[kind.Icon] = icon
		}
		if icons == nil {
			icons = make(map[string]media.IconArtwork)
		}
		icons[kind.ID] = icon
	}
	return icons, ctx.Err()
}

func readResourceIcon(files fs.FS, name string) (media.IconArtwork, error) {
	if !safeZIPPath(name) || !fs.ValidPath(name) {
		return media.IconArtwork{}, errors.New("icon path must be relative to the package")
	}
	info, err := fs.Stat(files, name)
	if err != nil {
		return media.IconArtwork{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > media.IconByteLimit {
		return media.IconArtwork{}, errors.New("icon must be a regular file within its byte budget")
	}
	file, err := files.Open(name)
	if err != nil {
		return media.IconArtwork{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, media.IconByteLimit+1))
	if err != nil {
		return media.IconArtwork{}, err
	}
	return media.ParseIconArtwork(name, data)
}

func (h *Host) restoreResourceIcons(provider Package) map[string]media.IconArtwork {
	if !validID(provider.ID) || !library.ValidName(provider.InstallationID) ||
		!slices.ContainsFunc(provider.Types, func(kind sdk.ResourceType) bool { return kind.Icon != "" }) {
		return nil
	}
	store, err := os.OpenRoot(h.directory)
	if err != nil {
		return nil
	}
	defer store.Close()
	installation, err := store.OpenRoot(filepath.Join(provider.ID, provider.InstallationID))
	if err != nil {
		return nil
	}
	defer installation.Close()
	icons, _ := readResourceIcons(h.ctx, installation.FS(), provider.Types, false)
	return icons
}
