package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func (d *Desktop) pluginIcon(c *ui.Context, id string, builtin bool) ui.Element {
	if id == "files" {
		id = plugins.ExplorerID
	}
	for _, provider := range d.pluginUI.packages {
		if provider.ID == id && provider.Builtin == builtin && !provider.Displaced {
			if artwork, ok := provider.NavigationIcon(); ok {
				return drawIconArtwork(c, artwork, 16, c.Theme().TextMuted)
			}
			break
		}
	}
	role := "settings.plugins"
	if builtin {
		if document, ok := documents.HistoryProvider(id); ok {
			return d.applicationIcon(c, "document."+document.Kind, 16)
		}
		switch id {
		case "files", plugins.ExplorerID:
			role = "file"
		case "git":
			role = "git"
		case "image-thumbnails", "production-media":
			role = "image"
		case "dcc":
			role = "box"
		case "unity":
			role = "layers"
		}
	}
	return d.applicationIcon(c, role, 16)
}

func (d *Desktop) pluginButton(c *ui.Context, id, label string, builtin, selected bool) ui.Element {
	ink := c.Theme().TextMuted
	if selected {
		ink = c.Theme().Text
	}
	return shellRowWithIcon(c, label, selected, ink, func() { d.pluginIcon(c, id, builtin) }).
		Tooltip(label).FillWidth().Padding(0, 10).Gap(8)
}
