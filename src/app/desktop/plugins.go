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
	startupOpen      bool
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
	if !d.providers.CanActivate() {
		settingsLine(c.Key("safe-mode"), t("plugin_safe_mode"))
	}
	settingsActionRow(c.Key("manage-plugin-packages"), func() {
		settingsFlatButton(c.Key("install-plugin"), t("install"), nil).
			Disabled(d.pluginUI.busy || d.pluginUI.settings.busy || !d.providers.CanActivate()).OnClick(d.choosePlugin)
	})
	packages := d.settingsPackages()
	for _, builtin := range []bool{true, false} {
		d.pluginOriginHeading(c, builtin)
		for _, provider := range packages {
			if provider.Builtin == builtin {
				d.localPluginRow(c.Key(provider.Generation), layout, provider)
			}
		}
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

func (d *Desktop) localPluginRow(c *ui.Context, layout settingsRecordLayout, provider plugins.Package) {
	d.pluginPackageRow(c, layout, provider, provider.Active(), func() {
		action := "enable"
		if provider.Enabled {
			action = "disable"
		}
		busy := d.pluginUI.busy || d.pluginUI.settings.busy
		disabled := busy || provider.Displaced || !provider.Enabled && !d.providers.CanActivate() ||
			!provider.Enabled && provider.Problem == plugins.ProtocolMismatch
		layout.button(c.Key("toggle-plugin"), 0, appLabel(c, "plugins."+action), nil, disabled).OnClick(func() {
			d.updatePlugins(func() error {
				return d.providers.SetEnabledExpected(provider.ID, provider.Generation, !provider.Enabled)
			})
		})
		if provider.Builtin {
			layout.empty(c.Key("remove-plugin-slot"), 1)
			return
		}
		layout.button(c.Key("remove-plugin"), 1, settingsLabel(c, "settings.uninstall_plugin"), nil, busy).OnClick(func() {
			d.pluginUI.remove, d.pluginUI.removeID = true, provider.ID
			d.pluginUI.removeName = settingsPluginTitle(c.Locale(), provider)
			d.pluginUI.removeGeneration = provider.Generation
		})
	})
}

func (d *Desktop) pluginOriginHeading(c *ui.Context, builtin bool) {
	label := "external"
	if builtin {
		label = "builtin"
	}
	settingsSectionHeading(c.Key(label), appLabel(c, "plugins."+label))
}

func pluginSettingsLayout(c *ui.Context) settingsRecordLayout {
	statuses := []string{appLabel(c, "plugins.enabled"), appLabel(c, "plugins.disabled"), appLabel(c, "plugins.paused")}
	return newSettingsRecordLayout(c, settingsContentWidth(c), statuses,
		settingsButtonColumn(c, nil, appLabel(c, "plugins.enable"), appLabel(c, "plugins.disable")),
		settingsButtonColumn(c, nil, settingsLabel(c, "settings.uninstall_plugin")))
}

func (d *Desktop) pluginPackageRow(c *ui.Context, layout settingsRecordLayout, provider plugins.Package, active bool, actions func()) {
	status := "disabled"
	if active {
		status = "enabled"
	} else if provider.Enabled {
		status = "paused"
	}
	name := settingsPluginTitle(c.Locale(), provider)
	layout.row(c, 48, appLabel(c, "plugins."+status), func() {
		ui.Row(c).MinWidth(0).FillWidth().AlignItems(ui.Center).Gap(settingsRowGap).Children(func() {
			d.pluginIcon(c, provider.ID, provider.Builtin)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				settingsLine(c, name)
				detail := provider.ID + " · " + provider.Version
				if provider.Problem != "" {
					detail = pluginStartupReason(c, provider.Problem)
				}
				settingsLine(c, detail).Tooltip(detail).FontSize(12 * settingsScale(c)).
					TextColor(paletteColors(c).muted)
			})
		})
	}, actions)
	settingsRowDivider(c.Key(provider.ID + "-" + provider.Generation + "-rule"))
}

func (d *Desktop) settingsPackages() []plugins.Package {
	packages := slices.Clone(d.pluginUI.packages)
	slices.SortStableFunc(packages, func(a, b plugins.Package) int {
		if a.Builtin && b.Builtin && a.Index != b.Index {
			return a.Index - b.Index
		}
		return strings.Compare(a.ID, b.ID)
	})
	return packages
}

func settingsPluginTitle(locale string, provider plugins.Package) string {
	if provider.Builtin {
		return provider.Localized(locale, "name", builtinPluginLabel(locale, provider.ID, provider.Name))
	}
	return provider.Localized(locale, "name", provider.Name)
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
			candidate := d.pluginUI.candidate
			ui.Text(c.Key("name"), candidate.Name).MinWidth(0).Wrap().Bold()
			ui.Text(c.Key("host"), settingsLabel(c, "settings.this_host")).Wrap()
			ui.Text(c.Key("identifier"), candidate.ID).Wrap()
			for _, installed := range d.pluginUI.packages {
				if installed.ID == candidate.ID && installed.Generation == candidate.ExpectedGeneration {
					ui.Textf(c.Key("installed-version"), settingsLabel(c, "settings.install_current_version"), installed.Version).Wrap()
					break
				}
			}
			ui.Textf(c.Key("package-version"), settingsLabel(c, "settings.install_package_version"), candidate.Version).Wrap()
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
		d.closeGitPage()
		d.closePreview()
		d.shellPage = workspaceOverviewPage
	}
	clear(d.thumbnailViews.failures)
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
