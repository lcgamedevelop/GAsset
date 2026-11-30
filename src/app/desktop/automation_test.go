package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestAutomationSettingsFollowAppLocale(t *testing.T) {
	for _, labels := range []struct {
		locale, title, empty, enable, copy, revoke string
		permissions                                []string
	}{
		{
			locale: "en", title: "Local MCP", empty: "Open a workspace to enable local MCP.",
			enable: "Enable Local MCP", copy: "Copy Client Configuration", revoke: "Revoke Access",
			permissions: []string{
				"Allow file changes in this workspace",
				"Allow managing mounted folders in this workspace",
				"Allow application and plugin administration",
			},
		},
		{
			locale: "zh-Hans", title: "本机 MCP", empty: "请先打开一个工作区以启用本机 MCP。",
			enable: "启用本机 MCP", copy: "复制客户端配置", revoke: "撤销访问",
			permissions: []string{"允许更改此工作区内的文件", "允许管理此工作区的绑定目录", "允许管理应用和插件"},
		},
	} {
		t.Run(labels.locale, func(t *testing.T) {
			workspace := library.Workspace{ID: "assets", Name: "GameBox 美术资源"}
			desktop := &Desktop{
				settings: library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}},
				pluginUI: pluginState{show: true, settings: settingsState{
					page: "automation", values: preferences.DefaultDesktop(),
				}},
			}
			tester := ui.NewTesterWith(desktop.view, 800, 560, ui.TesterOptions{Dark: true})
			tester.SetLocale(labels.locale)
			if !tester.HasText(labels.empty) {
				t.Fatalf("missing localized no-workspace prompt %q", labels.empty)
			}
			requireButton := func(label string, disabled bool) {
				t.Helper()
				button, ok := tester.AccessByRole(ui.RoleButton, label)
				if !ok || button.Offscreen || button.Bounds.W <= 0 || button.Disabled != disabled {
					t.Fatalf("unexpected action %q: %+v", label, button)
				}
			}

			desktop.session = &library.Session{Context: t.Context(), Workspace: workspace}
			tester.Frame()
			for _, text := range []string{labels.title, workspace.Name} {
				if !tester.HasText(text) {
					t.Fatalf("missing grant form text %q", text)
				}
			}
			for _, permission := range labels.permissions {
				if item, ok := tester.AccessByRole(ui.RoleCheckBox, permission); !ok || item.Offscreen {
					t.Fatalf("missing permission %q", permission)
				}
			}
			requireButton(labels.enable, false)
			desktop.automation.busy = true
			tester.Frame()
			requireButton(labels.enable, true)

			const endpoint = "http://127.0.0.1:45067/mcp"
			desktop.automation.busy = false
			desktop.automation.clients = map[string]*automation.Server{workspace.ID: {Grant: automation.Grant{Endpoint: endpoint}}}
			tester.Frame()
			if !tester.HasText(labels.title) || !tester.HasText(workspace.Name) || !tester.HasText(endpoint) {
				t.Fatal("active grant must show the title, original workspace name, and endpoint")
			}
			requireButton(labels.copy, false)
			requireButton(labels.revoke, false)
		})
	}
}
