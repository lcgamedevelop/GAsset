package desktop

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func (d *Desktop) iconSettings(c *ui.Context) {
	if d.runtime == nil || d.runtime.Icons == nil {
		return
	}
	store := d.runtime.Icons
	colors := paletteColors(c)
	layout := newSettingsRecordLayout(c, settingsContentWidth(c), nil, settingsActionColumn{width: settingsResetSize},
		settingsButtonColumn(c, nil, appLabel(c, "icons.replace")))
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		ui.Text(c, appLabel(c, "icons.hint")).FillWidth().Wrap().Padding(8, settingsFormInset).TextColor(colors.muted)
		_, problem := store.Snapshot()
		if d.pluginUI.iconsProblem != nil {
			problem = d.pluginUI.iconsProblem
		}
		if problem != nil {
			ui.Text(c, problem.Error()).FillWidth().Wrap().TextColor(c.Theme().Danger)
		}
		for _, group := range preferences.IconGroups() {
			ui.Text(c.Key("icon-group-"+group.ID), appLabel(c, "icons.group."+group.ID)).
				Role(ui.RoleHeading).Level(2).Bold().Wrap().Padding(10, settingsFormInset, 4)
			for _, id := range group.Roles {
				// The former Preview settings role stays valid in saved icon profiles.
				if id == "settings.preview" {
					continue
				}
				d.iconSettingsRow(c.Key(id), id, layout)
			}
		}
	})
}

func (d *Desktop) iconSettingsRow(c *ui.Context, id string, layout settingsRecordLayout) {
	store := d.runtime.Icons
	custom, exists := store.Lookup(id)
	state := &d.pluginUI.settings
	name := appLabel(c, "icons.default")
	if exists {
		name = custom.SourceName
	}
	title := appLabel(c, "icon."+id)
	if page, ok := strings.CutPrefix(id, "settings."); ok {
		if page == "plugins" {
			page = "plugin_overview"
		}
		title = settingsLabel(c, settingsPageLabelKey(page))
	}
	colors := paletteColors(c)
	layout.row(c, 48, "", func() {
		ui.Row(c).FillWidth().MinWidth(0).Gap(settingsRowGap).AlignItems(ui.Center).Children(func() {
			d.applicationIcon(c.Key("icon-art-"+id), id, 24)
			ui.Column(c).MinWidth(0).Grow(1).Children(func() {
				settingsLine(c, title)
				settingsLine(c, name).TextColor(colors.muted).FontSize(12 * settingsScale(c))
			})
		})
	}, func() {
		d.settingsResetButton(c, title, "icons", id)
		chooserTitle := appLabel(c, "icons.choose")
		layout.button(c.Key("icon-choose-"+id), 1, appLabel(c, "icons.replace"), nil, state.busy).
			OnClick(func() { d.updateCustomIcon(id, chooserTitle) })
	})
	settingsRowDivider(c.Key(id + "-rule"))
}

func iconSettingsButton(c *ui.Context, title string, disabled bool, action func()) {
	colors := paletteColors(c)
	color := colors.text
	button := ui.ButtonBase(c).MinWidth(0).Shrink(1).Clip().Height(max(30, c.Theme().FontSize+10)).Padding(0, 11).Radius(4).
		AlignItems(ui.Center).Justify(ui.Center).Label(title).Tooltip(title).Disabled(disabled).OnClick(action)
	if disabled {
		color = colors.muted
	} else if button.Pressed() {
		button.Background(colors.selected)
	} else if button.Hovered() {
		button.Background(colors.hover)
	}
	button.Children(func() { ui.Text(c, title).MinWidth(0).SingleLine().TextColor(color) })
}

func (d *Desktop) updateCustomIcon(id, pickerTitle string) {
	state := &d.pluginUI.settings
	if state.busy || d.closing {
		return
	}
	d.pluginUI.iconsProblem = nil
	state.busy = true
	done := make(chan struct{})
	state.writeDone = done
	go func() {
		defer close(done)
		var source string
		var err error
		cancelled := false
		if pickerTitle != "" {
			var paths []string
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent: d.window, Title: pickerTitle,
				Filters: []mygo.FileFilter{{Name: "SVG, PNG, JPEG", Extensions: []string{"svg", "png", "jpg", "jpeg"}}},
			})
			if len(paths) > 0 {
				source = paths[0]
			} else {
				cancelled = true
			}
		}
		if err == nil && !cancelled {
			_, err = d.runtime.Icons.Set(d.context, id, source)
		}
		d.window.Update(func() {
			state.busy = false
			state.writeDone = nil
			d.pluginUI.iconsProblem = err
		})
	}()
}

func (d *Desktop) customIcons() *preferences.IconStore {
	if d.runtime == nil {
		return nil
	}
	return d.runtime.Icons
}

func (d *Desktop) settingsNavigationRow(c *ui.Context, title, page string, selected bool) ui.Element {
	role := "settings." + page
	switch page {
	case "icons", "thumbnails":
		role = "image"
	case "file_actions":
		role = "copy"
	case "history":
		role = "document.artboard"
	case "unity":
		role = "box"
	case "plugin_overview":
		role = "settings.plugins"
	}
	row := d.iconRow(c, title, role, selected, true).Radius(4).MinWidth(0).Clip().Tooltip(title)
	if selected {
		row.FontWeight(500)
	}
	return row
}

func (d *Desktop) settingsActionIcon(c *ui.Context, role, label string) ui.Element {
	return d.iconRow(c, "", role, false, false).Size(28, 28).Justify(ui.Center).Label(label).Tooltip(label)
}

func settingsToolIcon(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	return shellRow(c, "", icon, false).Size(28, 28).Justify(ui.Center).Label(label).Tooltip(label)
}
