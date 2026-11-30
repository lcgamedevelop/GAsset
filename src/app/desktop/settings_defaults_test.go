package desktop

import (
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestSettingsShowsResetOnlyForChangedFields(t *testing.T) {
	store := preferences.OpenDesktop(t.TempDir())
	defaults := preferences.DefaultDesktop()
	d := &Desktop{runtime: &host.Runtime{DesktopSettings: store}, pluginUI: pluginState{
		settings: settingsState{page: "files", values: defaults},
	}}
	tester := ui.NewTester(d.pluginSettings, 1024, 700)
	tester.SetLocale("en")
	const label = "Restore default for Default file layout"
	if _, present := tester.AccessByRole(ui.RoleButton, label); present {
		t.Fatal("the default field exposes a reset button")
	}
	before, found := tester.AccessByRole(ui.RoleMenuButton, "Default file layout")
	if !found {
		t.Fatal("the default layout row is absent")
	}
	layout := "Columns"
	saved, err := store.Configure(t.Context(), preferences.DesktopPatch{FileLayout: &layout})
	if err != nil {
		t.Fatal(err)
	}
	d.pluginUI.settings.values = saved
	tester.Frame()
	icon, present := tester.AccessByRole(ui.RoleButton, label)
	after, editorPresent := tester.AccessByRole(ui.RoleMenuButton, "Default file layout")
	if !present || !editorPresent || icon.Disabled || icon.Bounds.X+icon.Bounds.W+settingsRowGap != after.Bounds.X ||
		icon.Bounds.Y+icon.Bounds.H/2 != after.Bounds.Y+after.Bounds.H/2 || before.Bounds != after.Bounds {
		t.Fatalf("the restore button does not precede the editor or moved it: %+v, %+v, %+v", icon, before.Bounds, after.Bounds)
	}
	d.pluginUI.settings.busy = true
	tester.Frame()
	busyIcon, present := tester.AccessByRole(ui.RoleButton, label)
	if !present || !busyIcon.Disabled || busyIcon.Bounds != icon.Bounds {
		t.Fatalf("the busy restore button is not disabled in place: %+v", busyIcon)
	}
	buttons := 0
	for _, item := range tester.AccessAll() {
		if item.Role == ui.RoleButton && item.Name == "Restore default settings" {
			buttons++
		}
	}
	if buttons != 1 {
		t.Fatalf("want one toolbar reset, got %d", buttons)
	}
}

func TestSettingsHeaderStaysOnOneRow(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			const width = 800
			value := preferences.DefaultDesktop()
			value.FontSize = 22
			d := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
				page: "general", values: value, returnQuery: "layout",
			}}}
			tester := ui.NewTester(d.view, width, 560)
			tester.SetLocale(locale)
			title, titleOK := tester.Find(settingsPath(locale, "general"))
			search, searchOK := tester.Find(settingsLabelFor(locale, "settings.search"))
			reset, resetOK := tester.Find(settingsLabelFor(locale, "settings.reset_all"))
			back, backOK := tester.Find(settingsLabelFor(locale, "settings.back_to_results"))
			if !titleOK || !searchOK || !resetOK || !backOK {
				t.Fatalf("missing a header control: title=%t search=%t reset=%t back=%t", titleOK, searchOK, resetOK, backOK)
			}
			if search.Y != reset.Y || search.Y != back.Y || title.Y >= search.Y+search.H ||
				title.X+title.W > back.X || back.X+back.W > search.X || search.X+search.W > reset.X ||
				reset.X+reset.W > width || search.W < 100 {
				t.Fatalf("header controls do not fit on a row: title=%+v back=%+v search=%+v reset=%+v",
					title, back, search, reset)
			}
		})
	}
}

func TestSettingsHeaderDividersStayAligned(t *testing.T) {
	const width = 800
	d := &Desktop{pluginUI: pluginState{show: true, settings: settingsState{
		page: "general", values: preferences.DefaultDesktop(),
	}}}
	tester := ui.NewTesterWith(d.view, width, 560, ui.TesterOptions{Dark: true})
	tester.SetLocale("en")
	divider := d.colors(true).divider
	lineColor := color.RGBA{R: divider.R, G: divider.G, B: divider.B, A: divider.A}
	for _, size := range []int{12, 13, 14, 15, 16, 18, 20, 22} {
		d.pluginUI.settings.values.FontSize = size
		for _, page := range []string{"general", "appearance"} {
			d.selectSettingsPage(page)
			tester.Frame()
			back, backOK := tester.AccessByRole(ui.RoleButton, "Back to files")
			title, titleOK := tester.Find(settingsPath("en", page))
			search, searchOK := tester.Find("Search settings")
			reset, resetOK := tester.Find("Restore default settings")
			if !backOK || !titleOK || !searchOK || !resetOK {
				t.Fatalf("missing a header control at %d px on %s", size, page)
			}
			frame := tester.Image()
			left, right := int(back.Bounds.X+back.Bounds.W)-2, width-settingsContentInset-2
			bottom := int(back.Bounds.Y + back.Bounds.H)
			if frame.RGBAAt(left, bottom) != lineColor || frame.RGBAAt(right, bottom) != lineColor {
				t.Fatalf("expected both dividers at y=%d at %d px on %s", bottom, size, page)
			}
			middle := back.Bounds.Y + back.Bounds.H/2
			for _, bounds := range []ui.Rect{title, search, reset} {
				if math.Abs(float64(bounds.Y+bounds.H/2-middle)) > 1 {
					t.Fatalf("header control %+v is off center at %d px on %s", bounds, size, page)
				}
			}
		}
	}
}

func TestScopedResetPreservesOtherSettings(t *testing.T) {
	directory := t.TempDir()
	store := preferences.OpenDesktop(directory)
	workspaces, err := library.OpenWorkspaces(directory)
	if err != nil {
		t.Fatal(err)
	}
	spec := library.SortSpec{Field: library.SortModified, Descending: true}
	if err := workspaces.SaveSort(spec); err != nil {
		t.Fatal(err)
	}
	d := &Desktop{store: workspaces, settings: workspaces.Snapshot(), runtime: &host.Runtime{DesktopSettings: store}}
	defaults := preferences.DefaultDesktop()
	next := defaults
	next.FileLayout, next.FileOpen = "Columns", preferences.OpenInFileInformation
	next.Theme, next.Language, next.ShowHidden = "dark", "en", true
	next.ConfirmTrash = false
	if _, err := store.Configure(t.Context(), preferences.DesktopChanges(defaults, next)); err != nil {
		t.Fatal(err)
	}
	run := func(jobs []settingsReset) preferences.Desktop {
		t.Helper()
		if len(jobs) == 0 {
			t.Fatal("no reset for changed settings in scope")
		}
		for _, job := range jobs {
			if _, err := job(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		value, err := store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	item := run(d.settingsResetJobs("files", "layout"))
	next.FileLayout = defaults.FileLayout
	if item != next {
		t.Fatalf("item reset changed a sibling: %+v", item)
	}
	page := run(d.settingsResetScope("files"))
	next.FileOpen, next.ShowHidden = defaults.FileOpen, defaults.ShowHidden
	if page != next {
		t.Fatalf("page reset changed another page: %+v", page)
	}
	category := run(d.settingsResetScope("basic"))
	basicDefaults := defaults
	basicDefaults.ConfirmTrash = next.ConfirmTrash
	if category != basicDefaults {
		t.Fatalf("category reset changed another category: %+v", category)
	}
	if got := run(d.settingsResetScope("resources")); got != defaults {
		t.Fatalf("file browsing defaults: %+v", got)
	}
	spec.FoldersFirst = library.DefaultSort().FoldersFirst
	if got := workspaces.Snapshot().Sort; got != spec {
		t.Fatalf("Folders first changed the sort column or direction: %+v", got)
	}
}

func TestExternalIgnoreChangeKeepsUnrelatedDraft(t *testing.T) {
	d := &Desktop{}
	base := library.DefaultGlobalIgnores()
	base.Revision = "1"
	d.syncGlobalIgnores(base, false, false)
	draft := &d.ignoreEditor.global
	draft.value.Patterns, draft.dirty = []string{"scratch/**"}, true
	latest := base
	latest.UseGitIgnore, latest.Revision = !base.UseGitIgnore, "2"
	d.syncGlobalIgnores(latest, false, false)
	if draft.value.UseGitIgnore != latest.UseGitIgnore || !draft.dirty ||
		!slices.Equal(draft.value.Patterns, []string{"scratch/**"}) || draft.value.Revision != "2" {
		t.Fatalf("global ignore notification changed the unrelated draft: %+v", draft)
	}
}
