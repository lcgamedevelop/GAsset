package thumbnails

import (
	"errors"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Provider struct {
	PluginID      string `json:"plugin_id"`
	TypeID        string `json:"type_id"`
	Name          string `json:"name"`
	Fallback      string `json:"fallback"`
	RequiresProbe bool   `json:"requires_probe"`
	Available     bool   `json:"available"`
}

// Providers reports the enabled candidates without opening sample files.
func (s *Service) Providers(extension string) ([]Provider, error) {
	extension = strings.TrimSpace(strings.ToLower(extension))
	if extension == "" || len(extension) > 64 || strings.ContainsAny(extension, "/\\\x00") {
		return nil, errors.New("enter a file extension")
	}
	if !strings.HasPrefix(extension, ".") {
		extension = "." + extension
	}
	providers := make([]Provider, 0)
	common, _, _ := s.CommonSettings()
	for _, pkg := range s.providers.Packages() {
		if !pkg.Active() {
			continue
		}
		for _, kind := range pkg.Types {
			if !slices.Contains(kind.Extensions, extension) {
				continue
			}
			available := kind.Renderer != "" && slices.Contains(pkg.Actions, "inspect")
			for _, capability := range pkg.Capabilities {
				if (capability.ID == "preview" || capability.ID == sdk.ThumbnailCapability) && (len(capability.Types) == 0 || slices.Contains(capability.Types, kind.ID)) {
					available = true
					break
				}
			}
			if pkg.Builtin {
				if format := commonFormat(pkg.ID, extension); format != "" {
					available = available && slices.Contains(common.EnabledFormats, format)
				}
			}
			providers = append(providers, Provider{
				PluginID: pkg.ID, TypeID: kind.ID, Name: pkg.Name, Fallback: "file",
				RequiresProbe: kind.Header != "", Available: available,
			})
		}
	}
	return providers, nil
}
