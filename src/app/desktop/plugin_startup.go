package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func (d *Desktop) pluginStartupDialog(c *ui.Context) {
	if !d.pluginUI.startupOpen || d.providers == nil {
		return
	}
	pluginStartupNotice(c, &d.pluginUI.startupOpen, d.providers.StartupReport(), func() {
		d.openSettings()
		d.selectSettingsPage("plugin_overview")
	})
}

func pluginStartupNotice(c *ui.Context, open *bool, report plugins.StartupReport, manage func()) {
	t := func(key string) string { return appLabel(c, "plugins.startup."+key) }
	width, height := c.Size()
	ui.Modal(c.Key("plugin-startup"), open, func() {
		ui.Column(c).Width(min(width-32, 764)).Padding(20).Gap(10).Children(func() {
			title := t("title")
			if len(report.Failures) == 0 && len(report.Refreshes) == 0 {
				title = t("safe_mode")
			} else if len(report.Failures) == 0 {
				title = t("refresh_title")
			}
			ui.Text(c.Key("heading"), title).FontSize(19).Bold().Wrap()
			if report.Interrupted {
				ui.Text(c.Key("interrupted"), t("interrupted")).Wrap()
			} else if report.SafeMode {
				ui.Text(c.Key("suspended"), t("suspended")).Wrap()
			}
			if report.Problem != "" {
				ui.Text(c.Key("problem"), t(string(report.Problem))).Wrap()
			}
			if len(report.Failures) != 0 {
				disabled := 0
				for _, failure := range report.Failures {
					if failure.Disabled {
						disabled++
					}
				}
				ui.Text(c.Key("summary"), fmt.Sprintf(t("summary"), disabled, len(report.Failures)-disabled)).Wrap()
			}
			if count := len(report.Failures) + len(report.Refreshes); count != 0 {
				startupFailureRow(c.Key("columns"), t("package"), t("origin"), t("reason"), t("result"))
				ui.Scroll(c.Key("failures")).FillWidth().Height(min(float32(48*count), max(88, height-290))).Children(func() {
					for _, failure := range report.Failures {
						name := failure.Name
						if failure.BuiltIn {
							name = builtinPluginLabel(c.Locale(), failure.ID, name)
						}
						origin, result := appLabel(c, "plugins.external"), appLabel(c, "plugins.paused")
						if failure.BuiltIn {
							origin = appLabel(c, "plugins.builtin")
						}
						if failure.Disabled {
							result = appLabel(c, "plugins.disabled")
						}
						startupFailureRow(c.Key(failure.Generation), name, origin, t(string(failure.Reason)), result)
					}
					for _, notice := range report.Refreshes {
						name := builtinPluginLabel(c.Locale(), notice.ID, notice.Name)
						startupFailureRow(c.Key("refresh-"+notice.ID), name, appLabel(c, "plugins.builtin"),
							t(string(notice.Reason)), t(string(notice.Disposition)))
					}
				})
			}
			if len(report.Refreshes) != 0 {
				ui.Text(c.Key("refresh-help"), t("refresh_help")).Wrap()
			}
			ui.Row(c.Key("actions")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				settingsButton(c.Key("manage"), t("manage")).OnClick(func() {
					*open = false
					manage()
				})
				settingsPrimaryButton(c.Key("continue"), t("continue")).OnClick(func() { *open = false })
			})
		})
	})
}

func startupFailureRow(c *ui.Context, name, origin, reason, result string) {
	ui.Row(c).FillWidth().MinHeight(44).Gap(8).AlignItems(ui.Center).Padding(4, 6).Children(func() {
		ui.Text(c.Key("name"), name).MinWidth(0).Grow(2).Wrap()
		ui.Text(c.Key("origin"), origin).MinWidth(0).Grow(1.5).Wrap()
		ui.Text(c.Key("reason"), reason).MinWidth(0).Grow(2.5).Wrap()
		ui.Text(c.Key("result"), result).MinWidth(0).Grow(3).Wrap()
	})
}

func pluginStartupReason(c *ui.Context, reason plugins.StartupReason) string {
	return appLabel(c, "plugins.startup."+string(reason))
}
