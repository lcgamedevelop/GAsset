package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func TestFileFilterGroupCheckboxTracksIndividualChanges(t *testing.T) {
	for _, remote := range []bool{false, true} {
		name := "Local"
		if remote {
			name = "Remote"
		}
		t.Run(name, func(t *testing.T) {
			d, pane := &Desktop{}, &browser{}
			state := &pane.fileFilter
			view := func(c *ui.Context) { d.renderFileFilter(c, pane, nil, false) }
			if remote {
				d.remote.filter.open = true
				state = &d.remote.filter.fileFilterState
				view = func(c *ui.Context) { d.remoteFileFilterDialog(c, remoteBrowser{}) }
			}
			state.options = prepareFileFilterOptions(plugins.FileExtensionOptions{
				Complete: true,
				Groups: []plugins.FileExtensionGroup{{PluginID: "dcc", Types: []plugins.FileExtensionType{
					{TypeID: "blender", Label: "Blender Scene", Extensions: []string{".blend"}},
					{TypeID: "fbx", Label: "FBX Scene", Extensions: []string{".FBX", ".fbx"}},
					{TypeID: "usd", Label: "USD Stage", Extensions: []string{".usd", ".usda", ".usdc", ".usdz"}},
					{TypeID: "usd-package", Label: "USD Package", Extensions: []string{".usdz"}},
				}}},
				Unregistered: []string{"", ".tmp", "." + strings.Repeat("x", library.MaxFilterExtensionBytes)},
			})
			tester := ui.NewTester(view, 500, 640)
			tester.SetLocale("en")
			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			check := func(label string, want ui.CheckState) {
				t.Helper()
				box, ok := tester.AccessByRole(ui.RoleCheckBox, label)
				if !ok || box.Offscreen || box.Checked != (want == ui.CheckOn) || box.Mixed != (want == ui.CheckMixed) {
					t.Fatalf("%q wanted check state %v, got checked=%v mixed=%v visible=%v", label, want, box.Checked, box.Mixed, ok && !box.Offscreen)
				}
			}
			assertExtensions := func(want ...string) {
				t.Helper()
				var query library.Query
				state.apply(&query)
				if !slices.Equal(query.Extensions, want) {
					t.Fatalf("filter extensions = %v, want %v", query.Extensions, want)
				}
			}
			const (
				dcc          = "Select all in DCC File Types"
				unregistered = "Select all in Unregistered"
			)
			assertExpanded := func(label string, want bool) {
				t.Helper()
				toggle, ok := tester.AccessByRole(ui.RoleButton, label)
				if !ok || toggle.Offscreen || toggle.Expanded != want {
					t.Fatalf("%q wanted expanded=%v, got %+v", label, want, toggle)
				}
			}
			assertExpanded("DCC File Types", true)
			assertExpanded("Unregistered", false)
			if tester.HasText(".tmp") || tester.HasText("No extension") {
				t.Fatal("Unregistered shows its suffixes on first open")
			}
			click("Unregistered")
			assertExpanded("Unregistered", true)
			bounds := func(label string) ui.Rect {
				t.Helper()
				rect, found := tester.Find(label)
				if !found {
					t.Fatalf("missing option label %q", label)
				}
				return rect
			}
			if len(state.rows) != 12 || tester.HasText("Blender Scene") || tester.HasText("USD Stage") || tester.HasText("FBX Scene") {
				t.Fatal("expected categories and unique suffixes without intermediate type rows")
			}
			checkboxX := func(text, name string) float32 {
				t.Helper()
				box, ok := tester.AccessByRole(ui.RoleCheckBox, name)
				if !ok || box.Offscreen || box.Bounds.X >= bounds(text).X {
					t.Fatalf("%q needs a leading checkbox", text)
				}
				return box.Bounds.X
			}
			category := checkboxX("DCC File Types", dcc)
			suffix := checkboxX(".blend", ".blend")
			if checkboxX("Unregistered", unregistered) != category || suffix <= category {
				t.Fatal("categories and their suffixes need distinct alignment")
			}
			for _, name := range []string{".FBX", ".fbx", ".usd", ".usda", ".usdc", ".usdz", "No extension", ".tmp"} {
				if checkboxX(name, name) != suffix || bounds(name).X != bounds(".blend").X {
					t.Fatalf("%q is outside the suffix level", name)
				}
			}

			click(".blend")
			assertExtensions(".blend")
			click(".blend")
			click(dcc)
			check(dcc, ui.CheckOn)
			assertExtensions(".FBX", ".blend", ".fbx", ".usd", ".usda", ".usdc", ".usdz")
			click(".usda")
			check(dcc, ui.CheckMixed)
			check(".usda", ui.CheckOff)
			click(dcc)
			check(dcc, ui.CheckOn)
			check(".usda", ui.CheckOn)
			click(".tmp")
			check(unregistered, ui.CheckMixed)
			click("Unregistered")
			assertExpanded("Unregistered", false)
			check(unregistered, ui.CheckMixed)
			if tester.HasText(".tmp") {
				t.Fatal("a collapsed group still shows its suffixes")
			}
			click(dcc)
			assertExtensions(".tmp")
			click(unregistered)
			check(unregistered, ui.CheckOn)
			assertExtensions(".tmp", "")

			click("DCC File Types")
			assertExpanded("DCC File Types", false)
			click("Search extensions")
			tester.Type(".usdz")
			assertExpanded("DCC File Types", true)
			if !tester.HasText(".usdz") {
				t.Fatal("search did not reveal the matching suffix")
			}
			click(dcc)
			assertExtensions(".tmp", "", ".usdz")
			click("DCC File Types")
			assertExpanded("DCC File Types", false)
			state.search = ""
			tester.Frame()
			assertExpanded("DCC File Types", false)
			assertExpanded("Unregistered", false)
			assertExtensions(".tmp", "", ".usdz")
		})
	}
}

func TestPreparedFileFilterReadsThePanesWorkspace(t *testing.T) {
	ready := make(chan struct{})
	close(ready)
	open := func(id, generation, extension string) *sessionOpen {
		options := prepareFileFilterOptions(plugins.FileExtensionOptions{
			Complete: true, CatalogRevision: 7, Unregistered: []string{extension},
		})
		options.sessionGeneration = generation
		return &sessionOpen{done: ready, value: &library.Session{
			Workspace: library.Workspace{ID: id}, Context: t.Context(), Generation: generation,
		}, fileFilters: fileFilterCache{prepared: options}}
	}
	first, second := open("first", "generation-one", ".first"), open("second", "generation-two", ".second")
	group := newFilePaneGroup("first", library.ViewState{})
	pane, other := group.first(), newFileBrowser("other", "second", library.ViewState{})
	group.browsers[other.paneID] = other
	desktop := &Desktop{
		settings: library.Settings{Active: "first"}, providers: &plugins.Host{},
		sessions:  map[string]*sessionOpen{"first": first, "second": second},
		filePanes: map[string]*filePaneGroup{"first": group},
	}
	current := pane
	tester := ui.NewTester(func(c *ui.Context) { desktop.filter(c, current) }, 520, 660)
	tester.Frame()
	if pane.fileFilter.options != first.fileFilters.prepared || first.fileFilters.attempt != nil {
		t.Fatal("opening Filter should use the workspace cache without requesting a task")
	}
	current = other
	other.fileFilter.search = ".first"
	other.fileFilter.preparedSearch, other.fileFilter.searchOptions = ".first", first.fileFilters.prepared
	other.fileFilter.searchBase = first.fileFilters.prepared
	tester.Frame()
	if other.fileFilter.options != second.fileFilters.prepared {
		t.Fatal("a prepared search from a different session appeared in the second workspace")
	}
	current = pane
	tester.Frame()
	if pane.fileFilter.options != first.fileFilters.prepared || first.fileFilters.attempt != nil {
		t.Fatal("returning to the first workspace did not reuse the prepared options")
	}

	current = other
	other.fileFilter.search, other.fileFilter.preparedSearch = ".second", ".second"
	other.fileFilter.searchBase = second.fileFilters.prepared
	result := *second.fileFilters.prepared
	other.fileFilter.searchOptions = &result
	tester.Frame()
	if other.fileFilter.options != &result {
		t.Fatal("the pane did not read its matching prepared search")
	}
	updated := *second.fileFilters.prepared
	second.fileFilters.prepared = &updated
	tester.Frame()
	if other.fileFilter.options != &updated {
		t.Fatal("a replaced base snapshot did not retire the earlier scoped search")
	}

	second.fileFilters.attempt = &fileFilterAttempt{state: workspaceTaskFailed, problem: errors.New("search unavailable")}
	second.fileFilters.searchPane, second.fileFilters.searchQuery = other, ".previous"
	tester.Frame()
	if tester.HasText("search unavailable") {
		t.Fatal("an earlier search's task status appeared under the new query")
	}
}

func TestExtensionFilterKeepsTheAttemptErrorAndRetry(t *testing.T) {
	const retryLabel = "Retry loading extensions"
	task := &fileFilterAttempt{kind: "extensions.prepare"}
	retries := 0
	task.retry = func() { retries++ }
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() { fileFilterTaskStatus(c, task, &fileFilterOptions{complete: true}, false) })
	}, 500, 280)
	tester.SetLocale("en")
	task.finish(context.Canceled)
	tester.Frame()
	if err := tester.Click(retryLabel); err != nil || retries != 1 {
		t.Fatalf("the cancelled attempt is not retryable: %v", err)
	}
	task.finish(errors.New("catalog unavailable"))
	tester.Frame()
	if !tester.HasText("catalog unavailable") {
		t.Fatal("a failed attempt did not show its error")
	}
	task.canRetry = func() bool { return false }
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, retryLabel); ok {
		t.Fatal("an obsolete failed attempt kept its Retry action")
	}
	task.canRetry = nil
	tester.Frame()
	if err := tester.Click(retryLabel); err != nil || retries != 2 {
		t.Fatalf("the failed attempt is not retryable: %v", err)
	}
}
func TestFileFilterGroupSelectionHonorsLimit(t *testing.T) {
	state := &fileFilterState{}
	for index := range library.MaxExtensionFilters - 1 {
		state.selected = append(state.selected, fmt.Sprintf(".ext%d", index))
	}
	group := fileFilterRow{label: "DCC File Types", extensions: []string{".usd", ".usda"}}
	tester := ui.NewTester(func(c *ui.Context) { (&Desktop{}).fileFilterGroupCheckbox(c, state, group, nil) }, 300, 35)
	tester.SetLocale("en")
	const label = "Select all in DCC File Types"
	box, ok := tester.AccessByRole(ui.RoleCheckBox, label)
	if !ok || !box.Disabled {
		t.Fatal("the group would admit more extensions than the query accepts")
	}
	state.selected = state.selected[:len(state.selected)-1]
	tester.Frame()
	if err := tester.Click(label); err != nil || len(state.selected) != library.MaxExtensionFilters {
		t.Fatalf("the full group must fit exactly at the limit: %v", err)
	}
	if err := tester.Click(label); err != nil || len(state.selected) != library.MaxExtensionFilters-2 {
		t.Fatalf("the group could not be cleared at the limit: %v", err)
	}
}

func TestFileExtensionChoicesAndRemovableChips(t *testing.T) {
	d := &Desktop{}
	pane, other := &browser{}, &browser{}
	upper, lower := ".PNG", ".png"
	other.fileFilter.selected = []string{upper}
	pane.fileFilter.options = prepareFileFilterOptions(plugins.FileExtensionOptions{
		Complete: true,
		Groups: []plugins.FileExtensionGroup{{PluginID: "image-thumbnails", Label: "Image Thumbnails",
			Types: []plugins.FileExtensionType{{TypeID: "image", Label: "Image", Extensions: []string{".PNG", ".jpg", ".png"}}}}},
		Unregistered: []string{"", ".unknown"},
	})
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			explorerToolbar(c, &pane.toolbarState, 460, explorerToolbarOptions{
				Filter:       func(c *ui.Context) { d.renderFileFilter(c, pane, nil, false) },
				FilterOpened: pane.fileFilter.resetGroupExpansion,
			})
			if len(pane.fileFilter.selected) != 0 {
				d.activeFileFilters(c, pane)
			}
		})
	}, 460, 440)
	tester.SetLocale("en")
	click := func(text string) {
		t.Helper()
		if err := tester.Click(text); err != nil {
			t.Fatal(err)
		}
	}
	click("Filter")
	if tester.HasText(".unknown") {
		t.Fatal("Unregistered was open by default")
	}
	click("Unregistered")
	if !tester.HasText(".unknown") {
		t.Fatal("Unregistered did not expand")
	}
	tester.Key(0, ui.KeyEscape)
	click("Filter")
	if tester.HasText(".unknown") {
		t.Fatal("Unregistered was open after reopening the filter")
	}
	if _, ok := tester.AccessByRole(ui.RoleCheckBox, "Folder"); ok {
		t.Fatal("the extension filter offers a Folder choice")
	}
	click(".PNG")
	click(".png")
	click(".jpg")
	if !slices.Equal(pane.fileFilter.selected, []string{upper, lower, ".jpg"}) {
		t.Fatalf("case-sensitive choices or their order were lost: %+v", pane.fileFilter.selected)
	}
	var files library.Query
	pane.fileFilter.apply(&files)
	if files.DirectoriesOnly || !files.MatchExtensionCase || !slices.Equal(files.Extensions, []string{upper, lower, ".jpg"}) {
		t.Fatalf("case-sensitive file choices: %+v", files)
	}
	click("Search extensions")
	tester.Type(".PNG")
	rows := pane.fileFilter.rows
	if len(rows) != 2 || rows[1].extension != upper {
		t.Fatalf("case-sensitive extension search: %+v", rows)
	}
	tester.Key(0, ui.KeyEscape)
	if pane.toolbarState.filterOpen || !tester.Focused("Filter") {
		t.Fatal("Escape did not return focus to Filter")
	}
	click("Remove .PNG filter")
	if !slices.Equal(pane.fileFilter.selected, []string{lower, ".jpg"}) ||
		!slices.Equal(other.fileFilter.selected, []string{upper}) {
		t.Fatalf("removing one chip changed other choices or panes: %+v, %+v", pane.fileFilter.selected, other.fileFilter.selected)
	}
	last, lastVisible := tester.Find("Remove .jpg filter")
	clear, clearVisible := tester.Find("Clear all")
	if !lastVisible || !clearVisible || clear.X < last.X+last.W || clear.X > last.X+last.W+8 {
		t.Fatalf("Clear all should follow the last chip: chip %+v, clear %+v", last, clear)
	}
	if !tester.Focused("Remove .png filter") {
		t.Fatal("removing a focused chip did not focus the next chip")
	}
	tester.Key(0, ui.KeySpace)
	if !slices.Equal(pane.fileFilter.selected, []string{".jpg"}) {
		t.Fatalf("keyboard removal did not preserve the remaining chip: %+v", pane.fileFilter.selected)
	}
	click("Clear all")
	if len(pane.fileFilter.selected) != 0 || tester.HasText("Remove .jpg filter") || pane.fileFilter.search != ".PNG" {
		t.Fatal("Clear all should remove chips and preserve the extension search")
	}
}

func TestFileFilterClearAllFitsNarrowPane(t *testing.T) {
	d := &Desktop{}
	pane := &browser{}
	for _, extension := range []string{".PNG", ".png", ".long-extension", ".another-extension"} {
		pane.fileFilter.selected = append(pane.fileFilter.selected, extension)
	}
	tester := ui.NewTester(func(c *ui.Context) { d.activeFileFilters(c, pane) }, 144, 60)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	clear, visible := tester.Find("全部取消")
	if !visible || clear.X < 0 || clear.X+clear.W > 144 {
		t.Fatalf("Clear all clipped out of the narrow pane: %+v", clear)
	}
	if err := tester.Click("全部取消"); err != nil || len(pane.fileFilter.selected) != 0 {
		t.Fatalf("Clear all is not reachable from the narrow pane: %v", err)
	}
}
