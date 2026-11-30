package desktop

import (
	"math"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const (
	fileInfoListMinimum  = 420
	fileInfoPanelMinimum = 230
	fileInfoMinimumWidth = fileInfoListMinimum + paneDividerWidth + fileInfoPanelMinimum
	fileInfoSplitRatio   = 0.77
)

type inspectorPathScroll struct {
	path  string
	state ui.ScrollState
}

func (d *Desktop) fileInfoHover(c *ui.Context, anchor ui.Element, entry library.Entry) {
	if !d.pluginUI.settings.values.FileInfoOnHover || entry.RootID == "" {
		return
	}
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		colors := paletteColors(c)
		width, _ := c.Size()
		tip.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(5, 0, 0, 0).
			Width(min(280, max(1, width-16))).Padding(10, 12).Radius(6).
			Background(colors.raised).Border(1, colors.border).Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.25)).
			Children(func() {
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					ui.Text(c, entry.Name).FillWidth().Wrap().Bold()
					ui.Text(c, fileTypeLabel(c, entry)).FillWidth().SingleLine().TextColor(colors.muted)
					ui.Box(c).FillWidth().Height(1).Background(colors.divider)
					fileInfoMetadata(c, entry)
				})
			})
	})
}

const fileDetailsButtonSize = 24

func (d *Desktop) fileDetailsAction(c *ui.Context, pane *browser, entry library.Entry, selected bool) {
	if d.pluginUI.settings.values.FileInfoOnHover || !selected || entry.RootID == "" {
		return
	}
	explorerToolbarButton(c.Key("open-file-details"), d.customIcons(), filesLabel(c, "file.details"),
		"info", fileDetailsButtonSize, false).OnClick(func() { d.openFileDetails(pane) })
}

func (d *Desktop) openFileDetails(pane *browser) {
	if d.isCurrentPane(pane) {
		d.focusFilePane(pane)
		pane.inspectorInPlace = true
		d.inspector = true
	}
}

func (d *Desktop) fileInfoSplit(c *ui.Context, pane *browser, width float32, results func(float32)) {
	room := width - paneDividerWidth
	ratio := pane.inspectorRatio
	if ratio == 0 {
		ratio = fileInfoSplitRatio
	}
	fit := func(value float32) float32 {
		return min(max(value, fileInfoListMinimum), room-fileInfoPanelMinimum)
	}
	first := fit(room * ratio)
	ui.Split(c.Key("file-info-split"), &first, func() { results(fit(first)) }, func() {
		d.inspect(c, pane)
	}).Grow(1).FillWidth().MinWidth(0).MinHeight(0).SplitReset(fit(room * fileInfoSplitRatio)).
		OnChange(func() {
			pane.inspectorRatio = fit(first) / room
			c.Invalidate()
		})
}

func (d *Desktop) inspect(c *ui.Context, pane *browser) {
	colors := paletteColors(c)
	workspaceFrame(c, ui.Column(c.Key("file-inspector"))).Fill().Children(func() {
		ui.Row(c).Height(34).Padding(0, 8).AlignItems(ui.Center).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, filesLabel(c, "inspector")).SingleLine().Grow(1)
			explorerToolbarButton(c.Key("close-file-inspector"), d.customIcons(), filesLabel(c, "inspector.close"),
				"close", 28, false).OnClick(func() {
				pane.inspectorInPlace = false
				d.inspector = false
			})
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(colors.divider)
		ui.Scroll(c.Key("file-inspector-content")).Grow(1).FillWidth().MinHeight(0).Padding(8).Gap(6).Children(func() {
			entry, selected := selectedEntry(pane)
			if !selected {
				ui.Text(c, filesLabel(c, "info.empty")).Wrap().TextColor(colors.muted)
				return
			}
			d.inspectorContents(c, pane, entry)
		})
	})
}

func (d *Desktop) inspectorContents(c *ui.Context, pane *browser, entry library.Entry) {
	colors := paletteColors(c)
	inspected := d.inspectAsset(pane, entry, false)
	ui.Row(c).FillWidth().Height(100).Center().Shrink(0).Children(func() {
		if inspected.bitmap != nil {
			ui.Image(c, inspected.bitmap).Fit(ui.Contain).Fill()
		} else {
			d.drawAssetIcon(c, entry, 44)
		}
	})
	ui.Text(c, entry.Name).Wrap().FillWidth()
	ui.Text(c, fileTypeLabel(c, entry)).SingleLine().TextColor(colors.muted)
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(colors.divider)
	fileInfoMetadata(c, entry)
	if entry.Directory && !entry.Ignored {
		if folder := entry.Folder; folder != nil && folder.State == library.FolderReady {
			ui.Textf(c, "%s %s / %s %s", d.formatCount(c, uint64(folder.Files)), filesLabel(c, "count.files"),
				d.formatCount(c, uint64(folder.Folders)), filesLabel(c, "count.folders")).Wrap()
		} else if entry.ID > 0 {
			ui.Button(c, filesLabel(c, "size.calculate")).FillWidth().OnClick(func() { d.calculateFolder(pane, entry) })
		}
	}
	if inspected.pending {
		ui.Text(c, appLabel(c, "preview.loading")).TextColor(colors.muted)
	}
	if inspected.err != nil {
		ui.Text(c, inspected.err.Error()).Wrap().TextColor(colors.muted)
		ui.Button(c, filesLabel(c, "preview.retry")).FillWidth().OnClick(func() { d.retryThumbnail(pane, entry) })
	}
	if inspected.info.Width > 0 && inspected.info.Height > 0 {
		ui.Textf(c, "%d × %d px", inspected.info.Width, inspected.info.Height)
	}
	if inspected.info.Title != "" {
		ui.Text(c, inspected.info.Title).Wrap()
	}
	if inspected.info.Project != "" {
		ui.Textf(c, "%s  %s", filesLabel(c, "info.project"), inspected.info.Project).Wrap()
	}

	presented := entry.Relative
	if root, ok := d.paneRoot(pane, entry.RootID); ok {
		presented = filepath.Join(root.Path, filepath.FromSlash(entry.Relative))
	}
	pathDisplay := ui.ScrollHorizontal(c.Key("inspector-path")).FillWidth().Height(24).
		Shrink(0).Scrollbars(false).AlignItems(ui.Center)
	scroll := ui.Local(pathDisplay, "path-scroll", func() inspectorPathScroll { return inspectorPathScroll{} })
	if scroll.path != presented {
		scroll.path = presented
		scroll.state.X = math.MaxFloat32
	}
	pathDisplay.TrackScroll(&scroll.state)
	pathDisplay.Children(func() {
		ui.Text(c, presented).SingleLine().Shrink(0).FontSize(12).TextColor(colors.muted)
	})
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(colors.divider)
	actionButton := func(key, iconRole string) ui.Element {
		label := filesLabel(c, key)
		button := ui.ButtonBase(c.Key(key)).Role(ui.RoleButton).Label(label).
			FillWidth().Height(28).Radius(4).Gap(6).Center()
		switch {
		case button.Pressed():
			button.Background(c.Theme().SurfacePressed)
		case button.Hovered():
			button.Background(colors.hover)
		}
		button.Children(func() {
			if iconRole != "" {
				d.applicationIcon(c, iconRole, 16)
			}
			ui.Text(c, label).SingleLine().Role(ui.RoleNone)
		})
		return button
	}
	for _, action := range []struct {
		key string
		run func()
	}{
		{"file.open", func() { d.openEntry(pane, entry) }},
		{"file.reveal", func() { d.reveal(pane, entry) }},
		{"file.copy.path", func() { d.copyPath(pane, entry) }},
	} {
		actionButton(action.key, "").OnClick(action.run)
	}
	actionButton("file.actions", "more").
		Menu(func(menu *ui.Menu) { d.entryMenu(c, menu, pane, entry) })
}

func fileInfoMetadata(c *ui.Context, entry library.Entry) {
	for _, field := range []struct{ key, value string }{
		{"info.size", entrySizeLabel(c, entry)},
		{"info.modified", modified(entry)},
	} {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, filesLabel(c, field.key)).Width(62).Shrink(0).Wrap().TextColor(paletteColors(c).muted)
			if field.key == "info.size" && folderSizePending(entry) {
				ui.Spinner(c).Size(14, 14).Label(field.value)
			} else {
				ui.Text(c, field.value).Grow(1).Wrap()
			}
		})
	}
}
