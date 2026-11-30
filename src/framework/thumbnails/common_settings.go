package thumbnails

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const commonSettingsFile = "common-thumbnail-settings.json"

var commonFormats = []string{"jpeg", "png", "bmp", "gif", "webp", "tiff", "ico", "svg"}

type CommonSettings struct {
	EnabledFormats      []string `json:"enabled_formats"`
	SizeMode            string   `json:"size_mode" jsonschema:"Automatic, Small (128 px), or Large (256 px)"`
	MaxSourceMiB        int      `json:"max_source_mib" jsonschema:"maximum source file size in MiB, between 1 and 128"`
	MaxDecodeMegapixels int      `json:"max_decode_megapixels" jsonschema:"maximum input decode pixels in megapixels, between 1 and 64"`
}

type commonSettingsFileBody struct {
	Version  int            `json:"version"`
	Settings CommonSettings `json:"settings"`
}

func CommonFormats() []string { return slices.Clone(commonFormats) }

func DefaultCommonSettings() CommonSettings {
	return CommonSettings{EnabledFormats: CommonFormats(), SizeMode: "Automatic", MaxSourceMiB: 64, MaxDecodeMegapixels: 32}
}

func (value CommonSettings) normalize() (CommonSettings, error) {
	if value.SizeMode != "Automatic" && value.SizeMode != "Small" && value.SizeMode != "Large" {
		return CommonSettings{}, errors.New("invalid thumbnail size mode")
	}
	if value.MaxSourceMiB < 1 || value.MaxSourceMiB > 128 {
		return CommonSettings{}, errors.New("thumbnail source limit must be between 1 and 128 MiB")
	}
	if value.MaxDecodeMegapixels < 1 || value.MaxDecodeMegapixels > 64 {
		return CommonSettings{}, errors.New("thumbnail decode limit must be between 1 and 64 megapixels")
	}
	if len(value.EnabledFormats) > len(commonFormats) {
		return CommonSettings{}, errors.New("invalid thumbnail format selection")
	}
	for _, name := range value.EnabledFormats {
		if !slices.Contains(commonFormats, name) {
			return CommonSettings{}, errors.New("unknown thumbnail format")
		}
	}
	selected := make([]string, 0, len(value.EnabledFormats))
	for _, name := range commonFormats {
		if slices.Contains(value.EnabledFormats, name) {
			selected = append(selected, name)
		}
	}
	value.EnabledFormats = selected
	return value, nil
}

func (value CommonSettings) bounds(requested int) int {
	switch value.SizeMode {
	case "Small":
		return 128
	case "Large":
		return 256
	default:
		return requested
	}
}

func commonFormat(providerID, extension string) string {
	format := strings.TrimPrefix(strings.ToLower(extension), ".")
	if providerID == "artboards" && format == "svg" {
		return format
	}
	if providerID != "image-thumbnails" {
		return ""
	}
	switch format {
	case "jpg":
		return "jpeg"
	case "tif":
		return "tiff"
	case "jpeg", "png", "bmp", "gif", "webp", "tiff", "ico":
		return format
	default:
		return ""
	}
}

func loadCommonSettings(stateDir string) (CommonSettings, error) {
	data, err := (library.Root{Path: stateDir}).ReadBounded(context.Background(), commonSettingsFile, 16<<10)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultCommonSettings(), nil
	}
	if err != nil {
		return DefaultCommonSettings(), err
	}
	var file commonSettingsFileBody
	if err := json.Unmarshal(data, &file); err != nil || file.Version != 1 {
		return DefaultCommonSettings(), errors.New("invalid or unsupported common thumbnail settings")
	}
	value, err := file.Settings.normalize()
	if err != nil {
		return DefaultCommonSettings(), err
	}
	return value, nil
}

func (s *Service) CommonSettings() (CommonSettings, uint64, error) {
	s.commonMu.RLock()
	defer s.commonMu.RUnlock()
	value := s.common
	value.EnabledFormats = slices.Clone(value.EnabledFormats)
	return value, s.commonRevision, s.commonError
}

func (s *Service) CommonRevision() uint64 {
	s.commonMu.RLock()
	defer s.commonMu.RUnlock()
	return s.commonRevision
}

func (s *Service) ConfigureCommon(ctx context.Context, value CommonSettings, expected uint64) error {
	value, err := value.normalize()
	if err != nil {
		return err
	}
	s.commonMu.Lock()
	defer s.commonMu.Unlock()
	if err := s.context.Err(); err != nil {
		return err
	}
	if expected != s.commonRevision {
		return errors.New("thumbnail settings changed; refresh before saving")
	}
	err = library.ReplaceFileContext(ctx, filepath.Join(s.stateDir, commonSettingsFile), func(file *os.File) error {
		return json.NewEncoder(file).Encode(commonSettingsFileBody{1, value})
	})
	if err == nil {
		s.common, s.commonError = value, nil
		s.commonRevision++
	}
	return err
}
