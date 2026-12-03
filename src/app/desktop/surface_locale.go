package desktop

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/assets"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

var surfaceLabels = sync.OnceValue(func() map[string]map[string]string {
	return map[string]map[string]string{"en": loadSurfaceLabels("en"), "zh-Hans": loadSurfaceLabels("zh-Hans")}
})

func loadSurfaceLabels(tag string) map[string]string {
	var labels map[string]string
	data, err := assets.Read("locales/surface-" + tag + ".json")
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(data, &labels); err != nil {
		panic(err)
	}
	return labels
}

func surfaceLabel(locale, key string) string {
	if strings.HasPrefix(locale, "zh") {
		if label := surfaceLabels()["zh-Hans"][key]; label != "" {
			return label
		}
	}
	if label := surfaceLabels()["en"][key]; label != "" {
		return label
	}
	return key
}

func appLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.app."+key)
}

func filesLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.explorer."+key)
}

func featureLabel(c *ui.Context, feature, fallback string) string {
	return builtinPluginLabel(c.Locale(), feature, fallback)
}

func builtinPluginLabel(locale, id, fallback string) string {
	var key string
	switch id {
	case "files", plugins.ExplorerID:
		key = "gasset.app.files"
	case "artboards":
		key = "gasset.ui.preview.name"
	case "class-diagrams":
		key = "gasset.diagram.class.name"
	case "mind-maps":
		key = "gasset.diagram.mindmap.name"
	case "git":
		key = "gasset.git.name"
	case "production-media":
		key = "gasset.app.production_media"
	case "image-thumbnails":
		key = "gasset.thumbnail.common.settings.title"
	case "dcc":
		key = "gasset.dcc.name"
	case "unity":
		key = "gasset.unity.name"
	default:
		return fallback
	}
	return surfaceLabel(locale, key)
}

func fileTypeLabel(c *ui.Context, entry library.Entry) string {
	if entry.Directory {
		return filesLabel(c, "folder")
	}
	if entry.Type.Provider == "Unregistered" {
		if entry.Type.ID == "extension:" {
			return "FILE"
		}
		return strings.TrimPrefix(entry.Type.Label, ".")
	}
	if entry.Type.Provider == "production-media" {
		return surfaceLabel(c.Locale(), "gasset.app.type."+entry.Type.ID)
	}
	if entry.Type.Provider == "image-thumbnails" {
		const imageLabel = "gasset.thumbnail.common.type."
		switch entry.Type.ID {
		case "image.ico":
			return surfaceLabel(c.Locale(), imageLabel+"ico")
		case "image":
			// The built-in raster provider shares one type ID across formats.
			if entry.Type.Label != "Image" {
				break
			}
			extension := strings.ToLower(filepath.Ext(entry.Name))
			switch extension {
			case ".jpg":
				extension = ".jpeg"
			case ".tif":
				extension = ".tiff"
			}
			switch extension {
			case ".jpeg", ".png", ".bmp", ".gif", ".webp", ".tiff":
				return surfaceLabel(c.Locale(), imageLabel+extension[1:])
			}
		}
	}
	return entry.Type.Label
}
