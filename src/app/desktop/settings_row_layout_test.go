package desktop

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func TestWorkspaceSettingsKeepAlignedColumnsAsMountsChange(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			primary := library.Root{ID: "main", Name: "Production assets", Path: "/workspace/" + strings.Repeat("long-reference-path/", 16)}
			archive := library.Root{ID: "archive", Name: "Archive assets", Path: "/archive/assets"}
			active := library.Workspace{
				ID: "studio", Name: strings.Repeat("Studio assets and production references ", 6),
				Roots: []library.Root{primary, archive}, DetachedRoots: []library.DetachedRoot{{ID: "reference", Name: "Reference assets"}},
			}
			other := library.Workspace{ID: "other", Name: "Other workspace"}
			ready := make(chan struct{})
			close(ready)
			desktop := &Desktop{
				settings:        library.Settings{Active: active.ID, Workspaces: []library.Workspace{active, other}},
				sessions:        map[string]*sessionOpen{active.ID: {done: ready, value: &library.Session{Workspace: active, Context: t.Context()}}},
				focused:         &browser{workspaceID: active.ID, place: library.ViewState{RootID: primary.ID}},
				workspaceMounts: workspaceMountState{status: map[library.Root]string{primary: "online", archive: "offline"}},
				pluginUI:        pluginState{show: true, settings: settingsState{page: "workspaces", values: preferences.DefaultDesktop()}},
			}
			label := func(key string) string { return surfaceLabel(locale, "gasset.app.workspace."+key) }
			tester := ui.NewTester(desktop.view, 1240, 850)
			tester.SetLocale(locale)
			check := func(width float32, switchLabel, currentStatus, otherStatus string) (ui.Rect, ui.Rect) {
				tester.Frame()
				rename := assertSettingsColumn(t, tester, width, 2, label("rename"))
				middle := assertSettingsColumn(t, tester, width, 2, label("mount"), switchLabel)
				remove := assertSettingsColumn(t, tester, width, 2, label("remove"))
				open := assertSettingsColumn(t, tester, width, 1, label("root.open"))
				change := assertSettingsColumn(t, tester, width, 3, label("root.rebind"), label("root.bind"))
				unmount := assertSettingsColumn(t, tester, width, 2, label("root.unmount"))
				if rename.X+rename.W > middle.X || middle.X+middle.W > remove.X || open.X+open.W > change.X || change.X+change.W > unmount.X {
					t.Fatal("settings actions overlap")
				}
				current, currentOK := tester.AccessByRole(ui.RoleText, label("root.current")+" · "+currentStatus)
				status, statusOK := tester.AccessByRole(ui.RoleText, otherStatus)
				path, pathOK := tester.AccessByRole(ui.RoleText, primary.Path)
				if !currentOK || !statusOK || !pathOK || current.Bounds.X != status.Bounds.X || path.Bounds.X+path.Bounds.W > status.Bounds.X {
					t.Fatalf("path and status lanes do not align: path %+v, current %+v, status %+v", path.Bounds, current.Bounds, status.Bounds)
				}
				return middle, change
			}
			check(1240, label("select"), label("root.online"), label("root.offline"))
			// Keep both rows in view while exercising the narrow layout.
			tester.SetSize(800, 1120)
			desktop.pluginUI.settings.values.FontSize = 22
			middle, change := check(800, label("select"), label("root.online"), label("root.offline"))
			desktop.workspaceMounts.status[primary], desktop.workspaceMounts.status[archive] = "unreadable", "online"
			desktop.sessions[other.ID] = &sessionOpen{done: ready, value: &library.Session{Workspace: other, Context: t.Context()}}
			nextMiddle, nextChange := check(800, label("mount"), label("root.unreadable"), label("root.online"))
			if middle.X != nextMiddle.X || middle.W != nextMiddle.W || change.X != nextChange.X || change.W != nextChange.W {
				t.Fatalf("action columns moved after status changed: %+v to %+v, %+v to %+v", middle, nextMiddle, change, nextChange)
			}
			rename := settingsButtons(tester, label("rename"))[1].Bounds
			tester.ClickAt(rename.X+rename.W/2, rename.Y+rename.H/2)
			if !desktop.addOpen || desktop.renameTarget != other.ID || desktop.addName != other.Name {
				t.Fatal("rename did not open the selected workspace")
			}
		})
	}
}

func TestClientConnectionSettingsReserveKeyStatusColumn(t *testing.T) {
	needsKey := remote.Profile{ID: "offline", Name: strings.Repeat("Server name ", 16), Address: "https://server.example/mcp"}
	available := remote.Profile{ID: "ready", Name: "Server", Address: "http://127.0.0.1:9080/mcp", Credential: "saved"}
	desktop := &Desktop{
		pluginUI: pluginState{show: true, settings: settingsState{page: "remote_client", values: preferences.DefaultDesktop()}},
		remote:   remoteState{profiles: []remote.Profile{needsKey, available}, store: &remote.Profiles{}},
	}
	desktop.pluginUI.settings.values.FontSize = 22
	tester := ui.NewTester(desktop.view, 800, 780)
	tester.SetLocale("en")
	tester.Frame()
	editLabel := surfaceLabel("en", "gasset.app.remote.edit")
	removeLabel := surfaceLabel("en", "gasset.app.remote.remove")
	edit := assertSettingsColumn(t, tester, 800, 2, editLabel)
	assertSettingsColumn(t, tester, 800, 2, removeLabel)
	desktop.remote.profiles[1].Credential = ""
	tester.Frame()
	if next := assertSettingsColumn(t, tester, 800, 2, editLabel); edit.X != next.X || edit.W != next.W {
		t.Fatalf("edit column moved after key status changed: %+v to %+v", edit, next)
	}
	second := settingsButtons(tester, editLabel)[1].Bounds
	tester.ClickAt(second.X+second.W/2, second.Y+second.H/2)
	if desktop.remote.draft.ID != available.ID {
		t.Fatal("edit opened the wrong profile")
	}
}

func TestNarrowSettingsSearchKeepsTheChoiceInsideItsColumn(t *testing.T) {
	store := preferences.OpenDesktop(t.TempDir())
	language, fontSize := "en", 22
	saved, err := store.Configure(t.Context(), preferences.DesktopPatch{Language: &language, FontSize: &fontSize})
	if err != nil {
		t.Fatal(err)
	}
	state := settingsState{page: "general", contentQuery: "language", values: saved}
	desktop := &Desktop{runtime: &host.Runtime{DesktopSettings: store}, pluginUI: pluginState{show: true, settings: state}}
	tester := ui.NewTester(desktop.view, 800, 650)
	tester.SetLocale("en")
	tester.Frame()
	choice, ok := tester.AccessByRole(ui.RoleMenuButton, "Interface language")
	if !ok || choice.Offscreen || choice.Bounds.W < 128 || choice.Bounds.X+choice.Bounds.W > 800-settingsContentInset-settingsContentGutter {
		t.Fatalf("narrow search result choice exceeds its control lane: %+v", choice)
	}
	restore, hasRestore := tester.AccessByRole(ui.RoleButton, "Restore default for Interface language")
	locate, hasLocate := tester.AccessByRole(ui.RoleButton, "Locate")
	if !hasRestore || !hasLocate || locate.Bounds.X+locate.Bounds.W > restore.Bounds.X ||
		restore.Bounds.X+restore.Bounds.W+settingsRowGap != choice.Bounds.X {
		t.Fatalf("search actions split the restore and its editor: %+v, %+v, %+v", locate.Bounds, restore.Bounds, choice.Bounds)
	}
}

func assertSettingsColumn(t *testing.T, tester *ui.Tester, width float32, count int, labels ...string) ui.Rect {
	t.Helper()
	items := settingsButtons(tester, labels...)
	if len(items) != count {
		t.Fatalf("%v: got %d buttons, want %d", labels, len(items), count)
	}
	first := items[0].Bounds
	for _, item := range items {
		r := item.Bounds
		if item.Offscreen || !item.Focusable || r.X != first.X || r.W != first.W || r.H != first.H || r.W < 44 || r.X+r.W > width {
			t.Fatalf("%v: button does not align with %+v: %+v", labels, first, item)
		}
	}
	return first
}

func settingsButtons(tester *ui.Tester, labels ...string) []ui.AccessInfo {
	var buttons []ui.AccessInfo
	for _, item := range tester.AccessAll() {
		if item.Role == ui.RoleButton && slices.Contains(labels, item.Name) {
			buttons = append(buttons, item)
		}
	}
	return buttons
}
