package automation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestShortcutSettingsMCPPatchAndPersistence(t *testing.T) {
	ctx := t.Context()
	stateDir := t.TempDir()
	store := preferences.OpenDesktop(stateDir)
	server := mcp.NewServer(&mcp.Implementation{Name: "settings-test", Version: "1"}, nil)
	registerDesktopSettings(server, Options{Administration: true, DesktopSettings: store})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	const configure = "gasset.framework.application.configure_settings"
	const read = "gasset.framework.application.settings"
	call := func(name string, args any, failure string) desktopSettingsResult {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if failure != "" {
			for _, item := range result.Content {
				if content, ok := item.(*mcp.TextContent); result.IsError && ok && strings.Contains(content.Text, failure) {
					return desktopSettingsResult{}
				}
			}
			t.Fatalf("expected %q in the tool error, got %+v", failure, result.Content)
		}
		if result.IsError {
			t.Fatalf("settings tool failed: %+v", result.Content)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var settings desktopSettingsResult
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	check := func(value desktopSettingsResult, id string, effective []string) {
		t.Helper()
		for _, action := range value.Shortcuts.Actions {
			if action.ID == id && slices.Equal(action.Effective, effective) && len(action.Defaults) > 0 {
				return
			}
		}
		t.Fatalf("missing effective bindings %v for %s", effective, id)
	}
	changes := 0
	store.OnChanged(func() { changes++ })
	patch := func(bindings map[string][]string) preferences.DesktopPatch {
		return preferences.DesktopPatch{Shortcuts: &shortcuts.Patch{Bindings: bindings}}
	}
	original := call(read, nil, "")
	if original.Shortcuts.Platform == "" {
		t.Fatal("platform is missing from the shortcut catalog")
	}
	renamed := call(configure, patch(map[string][]string{"rename": {"F8"}, "find_in_preview": {"Primary+KeyF"}}), "")
	check(renamed, "rename", []string{"F8"})
	check(renamed, "search", []string{"Primary+KeyF"})
	check(renamed, "find_in_preview", []string{"Primary+KeyF"})
	call(configure, patch(map[string][]string{"refresh": {"F8"}, "copy": {}}), "conflicts with rename")
	saved, err := preferences.OpenDesktop(stateDir).Snapshot()
	if err != nil || changes != 1 || !slices.Equal(shortcuts.Encode(saved.Shortcuts.Chords("rename")), []string{"F8"}) || saved.Shortcuts.Has("copy") {
		t.Fatalf("the restored settings included a rejected change: %+v, %v, %d notifications", saved, err, changes)
	}
	check(call(configure, patch(map[string][]string{"rename": {}}), ""), "rename", []string{""})
	call(configure, preferences.DesktopPatch{Shortcuts: &shortcuts.Patch{Reset: []string{"rename"}}}, "")
	if latest, err := store.Snapshot(); err != nil || latest.Shortcuts != nil || changes != 3 {
		t.Fatalf("default bindings were not restored: %+v, %v, %d notifications", latest, err, changes)
	}
}
