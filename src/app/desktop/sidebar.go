package desktop

import (
	"hash/crc32"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const (
	sidebarRailWidth        = 36
	sidebarMinimumWidth     = 96
	sidebarDividerGripInset = 3
	sidebarPadding          = 4
	sidebarEndPadding       = sidebarPadding - sidebarDividerGripInset
	sidebarButtonSize       = 28
	sidebarFooterHeight     = 30
	sidebarRowGap           = 2
	sidebarDefaultShare     = 42
	sidebarToggleDuration   = 180 * time.Millisecond
)

var sidebarToggleIcon = outlineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>`)

var workspaceAccents = [...]iconAccent{
	blueIconAccent, violetIconAccent, tealIconAccent, amberIconAccent, coralIconAccent,
	{0x216959, 0x83cfb8},
}

type sidebarMotion struct {
	collapsed bool
	active    bool
}

type sidebarLayout struct {
	width, normalWidth float32
}

func (layout sidebarLayout) rowWidth() float32 {
	return layout.width - 2*sidebarPadding
}

func (d *Desktop) workspaceShell(c *ui.Context, theme *ui.Theme, width, height float32) {
	shell := ui.Column(c.Key("workspace-shell")).Fill()
	preferred := d.sidebarWidth
	if preferred == 0 {
		preferred = max(170, width*0.14)
	}
	const workspaceMinimumWidth = 144
	maximum := max(sidebarMinimumWidth, width-workspaceMinimumWidth-paneDividerWidth-sidebarDividerGripInset)
	normalWidth := min(max(sidebarMinimumWidth, preferred), maximum)
	motion := ui.Local(shell, "sidebar-motion", func() sidebarMotion { return sidebarMotion{collapsed: d.sidebarCollapsed} })
	if motion.collapsed != d.sidebarCollapsed {
		motion.collapsed, motion.active = d.sidebarCollapsed, true
	}
	target := normalWidth
	label := "sidebar.collapse"
	if d.sidebarCollapsed {
		target = sidebarRailWidth
		label = "sidebar.expand"
	}
	layout := sidebarLayout{width: sidebarWidthSample(shell, target, maximum, motion), normalWidth: normalWidth}
	d.sidebarSize = layout.width

	shell.Children(func() {
		colors := paletteColors(c)
		if !d.sidebarCollapsed && !motion.active {
			divider := shellDividerTheme(theme, colors.divider)
			// Inset the native split so its pane limits match the application's drag bounds.
			nativeMinimum := divider.Space(10)
			start := sidebarMinimumWidth - nativeMinimum
			end := workspaceMinimumWidth + sidebarDividerGripInset - nativeMinimum
			size := layout.width - start
			ui.Themed(c.Key("sidebar-split-theme"), &divider).Background(ui.Transparent).
				Absolute().Start(start).End(end).Top(0).Bottom(0).Children(func() {
				ui.Split(c.Key("sidebar-width-divider"), &size, func() {}, func() {}).Fill().OnChange(func() {
					resized := min(max(sidebarMinimumWidth, size+start), maximum)
					if resized == normalWidth || d.closing {
						return
					}
					d.sidebarWidth = resized
					if d.paneWrites != nil && d.windowState != nil {
						d.paneWrites.queueSidebarWidth(resized)
					}
				})
			})
			ui.Box(c.Key("sidebar-width-grip")).Absolute().Start(layout.width-1).Top((height-30)/2).
				Size(3, 30).Radius(1).Background(colors.muted).ZIndex(1).PassThrough()
		} else {
			ui.Box(c.Key("sidebar-boundary")).Absolute().Start(layout.width).Top(0).Bottom(0).
				Width(paneDividerWidth).Background(colors.divider).PassThrough()
		}
		d.sidebarNavigation(c, theme, layout, height)

		// Both the native divider and the workspace use the same sampled width.
		contentStart := layout.width + paneDividerWidth + sidebarDividerGripInset
		ui.Column(c.Key("workspace-slot")).Absolute().Top(0).Bottom(0).Start(contentStart).End(0).Clip().
			Children(func() { d.workspaceRegion(c, theme, max(0, width-contentStart), height) })
		title := appLabel(c, label)
		shellRowWithColor(c.Key("sidebar-toggle"), "", sidebarToggleIcon, false, violetIconAccent.ink(c)).
			Size(sidebarButtonSize, sidebarButtonSize).Justify(ui.Center).Label(title).Tooltip(title).
			Absolute().Top(sidebarPadding).Start(layout.width - sidebarPadding - sidebarButtonSize).
			OnClick(func() { d.sidebarCollapsed = !d.sidebarCollapsed })
	})
}

func sidebarWidthSample(shell ui.Element, target, maximum float32, motion *sidebarMotion) float32 {
	const key = "sidebar-width"
	if !motion.active {
		return shell.Jump(key, target)
	}
	width := shell.Animate(key, target, sidebarToggleDuration)
	if width > maximum {
		shell.Jump(key, maximum)
		width = shell.Animate(key, target, sidebarToggleDuration)
	}
	motion.active = !shell.Settled(key)
	return width
}

func (d *Desktop) sidebarNavigation(c *ui.Context, theme *ui.Theme, layout sidebarLayout, height float32) {
	colors := paletteColors(c)
	rowWidth := layout.rowWidth()
	_, lineHeight := c.MeasureText(0, ui.Span{Text: "M"})
	rowHeight := max(32, lineHeight+4)
	if d.sidebarShare == 0 {
		d.sidebarShare = sidebarDefaultShare
	}
	sectionRoom := max(1, height-sidebarFooterHeight-paneDividerWidth)
	sectionMinimum := 2*sidebarPadding + sidebarButtonSize + sidebarRowGap + rowHeight
	minimumShare := min(50, 100*sectionMinimum/sectionRoom)
	share := min(max(minimumShare, d.sidebarShare), 100-minimumShare)

	ui.Column(c.Key("navigation")).Absolute().Start(0).Top(0).Bottom(0).Width(layout.width).Clip().PassThrough().
		Padding(0, sidebarDividerGripInset, 0, 0).Background(colors.sidebar).Children(func() {
		divider := shellDividerTheme(theme, colors.divider)
		ui.Themed(c.Key("sidebar-section-theme"), &divider).Background(ui.Transparent).FillWidth().Grow(1).MinHeight(0).
			Children(func() {
				ui.SplitVerticalPercent(c.Key("sidebar-sections"), &share,
					func() { d.sidebarPlugins(c, rowWidth, rowHeight) },
					func() { d.workspaceList(c, rowWidth, rowHeight) }).Fill().SplitReset(sidebarDefaultShare).
					OnChange(func() { d.sidebarShare = min(max(minimumShare, share), 100-minimumShare) })
				const gripWidth = 18
				ui.Box(c.Key("sidebar-sections-grip")).Absolute().Start((layout.width-gripWidth)/2).
					Top(sectionRoom*(share/100)-1).Size(gripWidth, 3).Radius(1).
					Background(c.Theme().TextMuted).PassThrough()
			})
		d.sidebarFooter(c, layout)
	})
}

func (d *Desktop) sidebarPlugins(c *ui.Context, width, rowHeight float32) {
	ui.Column(c.Key("features")).Fill().Padding(sidebarPadding, sidebarEndPadding, sidebarPadding, sidebarPadding).
		Gap(sidebarRowGap).Children(func() {
		sidebarHeading(c.Key("plugins-heading"), appLabel(c, "plugins"), width)
		page := d.shellPage
		if view, ok := d.remote.views[d.remote.active]; ok {
			page = view.feature
		}
		ui.Scroll(c.Key("plugin-rows")).FillWidth().Grow(1).MinHeight(0).Gap(sidebarRowGap).
			TrackScroll(&d.sidebarPluginScroll).ScrollbarStyle(sidebarScrollStyle).Children(func() {
			for _, feature := range shellFeatures {
				available, builtin := d.featureStatus(feature.id)
				if !available {
					continue
				}
				ink := c.Theme().TextMuted
				selected := page == feature.id || feature.id == "files" && page == ""
				if selected {
					ink = c.Theme().Text
				}
				label := featureLabel(c, feature.id, feature.title)
				sidebarButton(c.Key(feature.id), label, width, 0, selected, ink, func() {
					d.pluginIcon(c, feature.id, builtin)
				}).Height(rowHeight).Disabled(d.session == nil && d.remote.active == "").
					OnClick(func() { d.openFeature(feature.id, feature.title, feature.typeID) })
			}
		})
	})
}

var sidebarScrollStyle = ui.ScrollbarStyle{ThumbWidth: 3, TrackWidth: 5, Flush: true}

func (d *Desktop) workspaceList(c *ui.Context, width, rowHeight float32) {
	section := ui.Column(c.Key("workspace-drop")).Fill().
		Padding(sidebarPadding, sidebarEndPadding, sidebarPadding, sidebarPadding).Gap(sidebarRowGap)
	busy := d.closing || d.workspaceChange != nil
	if !busy {
		if paths := section.DroppedFiles(); len(paths) > 0 {
			d.beginAdd()
			d.addFolders(paths)
		}
	}
	section.Children(func() {
		sidebarHeading(c.Key("workspaces-heading"), appLabel(c, "workspaces"), width).Children(func() {
			add := appLabel(c, "workspace.add")
			d.iconRow(c.Key("workspace-add"), "", "plus", false, false).
				Absolute().End(0).Top(0).Size(sidebarButtonSize, sidebarButtonSize).Padding(0).
				Justify(ui.Center).Radius(6).Label(add).Tooltip(add).Disabled(busy).OnClick(d.beginAdd)
		})
		ui.Scroll(c.Key("workspaces")).FillWidth().Grow(1).MinHeight(0).Gap(sidebarRowGap).
			TrackScroll(&d.sidebarWorkspaceScroll).ScrollbarStyle(sidebarScrollStyle).Children(func() {
			for _, workspace := range d.settings.Workspaces {
				selected := workspace.ID == d.settings.Active
				button := d.workspaceRow(c.Key(workspace.ID), workspace, width, rowHeight, selected, busy)
				if selected && d.sidebarLastWorkspace != workspace.ID {
					button.ScrollIntoView()
				}
			}
		})
		d.sidebarLastWorkspace = d.settings.Active
	})
}

func sidebarHeading(c *ui.Context, label string, width float32) ui.Element {
	return ui.Row(c).FillWidth().Height(sidebarButtonSize).Shrink(0).Padding(0, 0, 0, 6).AlignItems(ui.Center).
		Children(func() { sidebarCaption(c, label, width-sidebarButtonSize-6, c.Theme().TextMuted) })
}

func (d *Desktop) workspaceRow(c *ui.Context, workspace library.Workspace, width, height float32, selected, busy bool) ui.Element {
	row := ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center)
	var open ui.Element
	row.Children(func() {
		showActions := width >= 2*sidebarButtonSize
		menu := func(menu *ui.Menu) { d.workspaceActions(c, menu, workspace) }
		open = sidebarButton(c.Key("open"), workspace.Name, width, sidebarButtonSize, selected, c.Theme().Text,
			func() { workspaceInitial(c, workspace) }).Height(height).
			Disabled(busy).OnClick(func() { d.selectWorkspace(workspace.ID) })
		if !busy {
			open.ContextMenu(menu)
		}
		if showActions {
			label := appLabel(c, "workspace.actions")
			actions := d.iconRow(c.Key("menu"), "", "more", false, false).
				Absolute().End(0).Top((height-sidebarButtonSize)/2).Size(sidebarButtonSize, sidebarButtonSize).
				Padding(0).Justify(ui.Center).Radius(6).Label(label).Tooltip(label).Disabled(busy)
			if !row.Hovered() && !actions.FocusVisible() {
				actions.Opacity(0)
			}
			actions.PopoverMenuButton(menu)
		}
	})
	return open
}

func (d *Desktop) workspaceActions(c *ui.Context, menu *ui.Menu, workspace library.Workspace) {
	if menu.Item(appLabel(c, "workspace.rename")).ID("rename").Chosen() {
		d.beginRename(workspace)
	}
	if len(workspace.Roots) > 0 {
		root := workspace.Roots[0].Path
		if menu.Item(appLabel(c, "file.reveal")).ID("reveal").Chosen() {
			go mygo.Shell.ShowItemInFolder(root)
		}
		if menu.Item(appLabel(c, "file.copy.path")).ID("copy-path").Chosen() {
			c.Services().WriteClipboard(root)
		}
	}
	if d.readyWorkspaceSession(workspace.ID) != nil && menu.Item(appLabel(c, "workspace.close")).ID("close-workspace").Chosen() {
		d.closeWorkspace(workspace.ID)
	}
	menu.Separator()
	if menu.Item(appLabel(c, "workspace.remove")).ID("remove").Chosen() {
		d.removeTarget, d.removeOpen = workspace.ID, true
	}
}

func workspaceInitial(c *ui.Context, workspace library.Workspace) {
	letter, length := utf8.DecodeRuneInString(strings.TrimSpace(workspace.Name))
	if length == 0 {
		letter = '?'
	}
	accent := workspaceAccents[crc32.ChecksumIEEE([]byte(workspace.ID))%uint32(len(workspaceAccents))]
	ui.Text(c, string(unicode.ToUpper(letter))).SingleLine().Width(16).Shrink(0).FontSize(15).FontWeight(600).
		TextColor(accent.ink(c)).TextAlign(ui.Center).Role(ui.RoleNone).PassThrough()
}

func (d *Desktop) sidebarFooter(c *ui.Context, layout sidebarLayout) {
	colors := paletteColors(c)
	const toolsWidth = 2 * (sidebarButtonSize + sidebarRowGap)
	available := layout.rowWidth()
	settings := appLabel(c, "settings")
	captionWidth, _ := c.MeasureText(0, ui.Span{Text: settings})
	settingsWidth := min(sidebarButtonSize+captionWidth+4, layout.normalWidth-2*sidebarPadding-toolsWidth)

	ui.Row(c.Key("sidebar-footer")).FillWidth().Height(sidebarFooterHeight).Shrink(0).Gap(sidebarRowGap).
		Padding(0, sidebarEndPadding, 0, sidebarPadding).AlignItems(ui.Center).Justify(ui.Start).Background(colors.raised).
		BorderWidth(1, 0, 0, 0).BorderColor(colors.divider).Children(func() {
		button := sidebarButton(c.Key("settings"), settings, min(available, settingsWidth), 0, false, c.Theme().Text, func() {
			d.applicationIcon(c, "settings", 16)
		}).Bind(&d.shortcutFocus.sidebar).Height(sidebarButtonSize).Radius(6).OnClick(func() {
			d.sidebarRestoreSettingsFocus = true
			d.openSettings()
		})
		shortcutTooltip(c, button, settings, "settings")
		if d.sidebarRestoreSettingsFocus {
			d.sidebarRestoreSettingsFocus = false
			button.Focus()
		}
		if available >= settingsWidth+sidebarRowGap+sidebarButtonSize {
			d.terminalToggle(c)
		}
		if available >= settingsWidth+toolsWidth {
			d.hostSwitcher(c.Key("active-host"))
		}
	})
}

func sidebarButton(c *ui.Context, label string, width, trailing float32, selected bool, ink ui.Color, icon func()) ui.Element {
	row := shellRowBase(c, label, selected).Width(width).Shrink(0).Padding(0, 0, 0, 6).Tooltip(label)
	return row.Children(func() {
		icon()
		sidebarCaption(c, label, width-sidebarButtonSize-trailing, ink)
	})
}

func sidebarCaption(c *ui.Context, label string, width float32, ink ui.Color) {
	if width > 0 {
		// Keep the full single-line run at its leading anchor while the clip moves.
		ui.Row(c.Key("caption")).Width(width).MinWidth(0).Shrink(0).Clip().PassThrough().Children(func() {
			ui.Text(c, label).SingleLine().Shrink(0).TextColor(ink).Role(ui.RoleNone).PassThrough()
		})
	}
}
