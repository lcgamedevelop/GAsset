package desktop

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

type pluginState struct {
	iconsProblem     error
	settings         settingsState
	show             bool
	busy             bool
	confirm          bool
	packages         []plugins.Package
	candidate        plugins.Candidate
	archive          string
	remove           bool
	removeID         string
	removeName       string
	removeGeneration string
	change           chan struct{}
}

func (d *Desktop) pluginList(c *ui.Context) {
	if d.remote.active != "" {
		d.remotePluginList(c)
		return
	}
	if d.providers == nil {
		d.settingsUnavailable(c, "settings.provider_unavailable")
		return
	}
	t := func(key string) string { return settingsLabel(c, "settings."+key) }
	colors := paletteColors(c)
	layout := pluginSettingsLayout(c)
	ui.Text(c, t("plugin_scope")).TextColor(colors.muted).Wrap().Margin(8, 0, 3)
	settingsActionRow(c.Key("manage-plugin-packages"), func() {
		if available := d.providers.RestorableBundles(); len(available) != 0 {
			ui.MenuButton(c.Key("restore-bundled"), t("restore_builtin"), func(menu *ui.Menu) {
				for _, missing := range available {
					if menu.Item(settingsPluginTitle(c.Locale(), missing)).ID(missing.ID).Disabled(d.pluginUI.busy || d.pluginUI.settings.busy).Chosen() {
						id := missing.ID
						d.updatePlugins(func() error { return d.providers.RestoreBundled(id) })
					}
				}
			}).MinWidth(0).Shrink(1).Clip().Tooltip(t("restore_builtin")).AlignItems(ui.Center).Justify(ui.Center)
		}
		settingsFlatButton(c.Key("install-plugin"), t("install"), nil).Disabled(d.pluginUI.busy || d.pluginUI.settings.busy).OnClick(d.choosePlugin)
	})
	for _, provider := range d.settingsPackages() {
		row := c.Key(provider.ID)
		d.pluginPackageRow(row, layout, provider, func() {
			action := "enable"
			if provider.Enabled {
				action = "disable"
			}
			layout.button(row.Key("toggle-plugin"), 0, appLabel(c, "plugins."+action), nil, d.pluginUI.busy || d.pluginUI.settings.busy).OnClick(func() {
				d.updatePlugins(func() error {
					return d.providers.SetEnabledExpected(provider.ID, provider.Generation, !provider.Enabled)
				})
			})
			if !provider.Builtin || provider.InstallationID != "" {
				layout.button(row.Key("remove-plugin"), 1, t("uninstall_plugin"), nil, d.pluginUI.busy || d.pluginUI.settings.busy).OnClick(func() {
					d.pluginUI.remove, d.pluginUI.removeID = true, provider.ID
					d.pluginUI.removeName = settingsPluginTitle(c.Locale(), provider)
					d.pluginUI.removeGeneration = provider.Generation
				})
			} else {
				layout.empty(row.Key("remove-plugin-slot"), 1)
			}
		})
	}
	if d.pluginUI.remove {
		if ui.AlertDialog(c, &d.pluginUI.remove, t("uninstall_plugin_title"),
			fmt.Sprintf(t("uninstall_plugin_detail"), d.pluginUI.removeName, t("this_host")),
			appLabel(c, "cancel"), t("uninstall_plugin")) == 1 {
			id, generation := d.pluginUI.removeID, d.pluginUI.removeGeneration
			d.updatePlugins(func() error {
				outcome, err := d.providers.RemoveExpected(id, generation)
				if outcome.CleanupPending {
					return errors.New("provider removed and installation cleanup is pending")
				}
				return err
			})
		}
	}
}

func pluginSettingsLayout(c *ui.Context) settingsRecordLayout {
	statuses := []string{appLabel(c, "plugins.user"), appLabel(c, "plugins.builtin")}
	return newSettingsRecordLayout(c, settingsContentWidth(c), statuses,
		settingsButtonColumn(c, nil, appLabel(c, "plugins.enable"), appLabel(c, "plugins.disable")),
		settingsButtonColumn(c, nil, settingsLabel(c, "settings.uninstall_plugin")))
}

func (d *Desktop) pluginPackageRow(c *ui.Context, layout settingsRecordLayout, provider plugins.Package, actions func()) {
	source := appLabel(c, "plugins.user")
	if provider.Builtin {
		source = appLabel(c, "plugins.builtin")
	}
	name := settingsPluginTitle(c.Locale(), provider)
	layout.row(c, 48, source, func() {
		ui.Row(c).MinWidth(0).FillWidth().AlignItems(ui.Center).Gap(settingsRowGap).Children(func() {
			d.pluginIcon(c, provider.ID, provider.Builtin)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				settingsLine(c, name)
				settingsLine(c, provider.ID+" · "+provider.Version).FontSize(12 * settingsScale(c)).
					TextColor(paletteColors(c).muted)
			})
		})
	}, actions)
	settingsRowDivider(c.Key(provider.ID + "-rule"))
}

func (d *Desktop) settingsPackages() []plugins.Package {
	order := []string{"class-diagrams", "mind-maps", plugins.ExplorerID, "git", "image-thumbnails", "dcc", "unity", "artboards"}
	packages := slices.Clone(d.pluginUI.packages)
	slices.SortStableFunc(packages, func(a, b plugins.Package) int {
		if !a.Builtin || !b.Builtin {
			if a.Builtin {
				return -1
			}
			if b.Builtin {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		}
		return slices.Index(order, a.ID) - slices.Index(order, b.ID)
	})
	return packages
}

func settingsPluginTitle(locale string, provider plugins.Package) string {
	if provider.Builtin {
		return builtinPluginLabel(locale, provider.ID, provider.Name)
	}
	return provider.Name
}

func (d *Desktop) choosePlugin() {
	title := settingsLabelFor(d.pluginUI.settings.values.Language, "settings.install_plugin_title")
	filterName := settingsLabelFor(d.pluginUI.settings.values.Language, "settings.plugin_package")
	d.pluginUI.busy = true
	go func() {
		files, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: d.window, Title: title,
			Filters: []mygo.FileFilter{{Name: filterName, Extensions: []string{"zip"}}},
		})
		var manifest plugins.Candidate
		if err == nil && len(files) != 0 {
			manifest, err = d.providers.PrepareInstall(files[0])
		}
		d.window.Update(func() {
			d.pluginUI.busy = false
			d.report(err)
			if err == nil && len(files) != 0 {
				d.pluginUI.archive, d.pluginUI.candidate = files[0], manifest
				d.pluginUI.confirm = true
			}
		})
	}()
}

func (d *Desktop) installDialog(c *ui.Context) {
	ui.Modal(c.Key("install-plugin"), &d.pluginUI.confirm, func() {
		ui.Column(c).Width(460).Padding(24).Gap(10).ClipX().Children(func() {
			ui.Text(c, settingsLabel(c, "settings.install_plugin_title")).FontSize(19).Bold()
			ui.Textf(c, "%s %s", d.pluginUI.candidate.Name, d.pluginUI.candidate.Version).MinWidth(0).Wrap().Bold()
			for _, action := range d.pluginUI.candidate.Actions {
				ui.Text(c, action).MinWidth(0).Wrap().TextColor(c.Theme().TextMuted)
			}
			ui.Text(c, settingsLabel(c, "settings.install_permission_notice")).Wrap()
			ui.Row(c).Gap(8).Children(func() {
				ui.Spacer(c)
				settingsButton(c, appLabel(c, "cancel")).OnClick(func() { d.pluginUI.confirm = false })
				settingsPrimaryButton(c, settingsLabel(c, "settings.install_confirm")).OnClick(func() {
					archive, manifest := d.pluginUI.archive, d.pluginUI.candidate
					d.pluginUI.confirm = false
					d.updatePlugins(func() error { return d.providers.Install(archive, manifest) })
				})
			})
		})
	})
}

func (d *Desktop) updatePlugins(work func() error) {
	if d.closing || d.pluginUI.change != nil {
		return
	}
	d.pluginUI.busy = true
	done := make(chan struct{})
	d.pluginUI.change = done
	go func() {
		defer close(done)
		err := work()
		d.window.Update(func() {
			d.pluginUI.busy = false
			d.pluginUI.change = nil
			d.providersChanged(err)
		})
	}()
}

func (d *Desktop) providersChanged(err error) {
	d.pluginUI.packages = d.providers.Packages()

	for _, server := range d.automation.clients {
		server.RefreshWorkspaceTools()
	}
	d.report(err)
	if d.closing {
		return
	}
	if !d.featureAvailable(d.shellPage) {
		d.closePreview()
		d.shellPage = ""
	}
	d.inspections = make(map[assetKey]assetInspection)
	d.inspectionQueue = nil
	providerRevision := d.providers.Revision()
	for id, open := range d.sessions {
		if open.fileFilters.started && open.fileFilters.providersSeen != providerRevision {
			d.refreshWorkspaceFileFilters(id, open)
		}
	}
	for _, group := range d.filePanes {
		for _, pane := range group.browsers {
			pane.filesDirty = true
			for kind, page := range pane.documentPages {
				if page.viewer != nil && !d.rememberedProviderCurrent(page.viewer) {
					page.viewer = nil
					pane.documentPages[kind] = page
				}
			}
			if pane.kind != "" {
				if _, _, available := d.providers.ResourceType(pane.collectionProvider, pane.kind); !available {
					pane.kind, pane.collectionLabel, pane.collectionProvider = "", "", ""
				}
			}
		}
	}
	if d.git.show && d.git.scope.Session != nil {
		if provider, available := d.providers.Find("git"); !available || provider.Generation != d.git.scope.Generation {
			d.closeGitPage()
		}
		d.retireGitComparison(func(id, generation string) bool {
			provider, active := d.providers.Find(id)
			return active && provider.Generation == generation
		})
	}
	previewProvider, previewAvailable := d.providers.Find(d.preview.owner.ProviderID)
	if (d.preview.full || d.preview.quick || d.preview.markdown != nil) &&
		(!previewAvailable || previewProvider.Generation != d.preview.owner.Generation) {
		d.closePreview()
	}
	if pending := d.documentResume; pending != nil && !d.rememberedProviderCurrent(pending.viewer) {
		d.cancelDocumentResume()
	}
	if d.preview.pngJob != nil {
		provider, available := d.providers.Find(d.preview.pngOwner.ProviderID)
		if !available || provider.Generation != d.preview.pngOwner.Generation {
			d.preview.pngJob.Cancel()
		}
	}
	if job := d.preview.svgJob; job != nil && !d.previewSVGOwnerAvailable(job.owner) {
		job.cancel()
	}
	for _, opening := range d.sessions {
		select {
		case <-opening.done:
			if opening.value != nil {
				opening.value.Refresh()
			}
		default:
		}
	}
}
