package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

type settingsReset func(context.Context) (func(), error)

type desktopDefaultField struct {
	page, key string
	restore   func(*preferences.Desktop, preferences.Desktop)
}

var desktopDefaultFields = []desktopDefaultField{
	{"general", "defaultFeature", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.StartupPage = defaults.StartupPage
	}},
	{"general", "windowCloseMode", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.WindowClose = defaults.WindowClose
	}},
	{"files", "layout", func(value *preferences.Desktop, defaults preferences.Desktop) { value.FileLayout = defaults.FileLayout }},
	{"files", "openWith", func(value *preferences.Desktop, defaults preferences.Desktop) { value.FileOpen = defaults.FileOpen }},
	{"files", "completion", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.PathCompletion = defaults.PathCompletion
	}},
	{"files", "fileInfoOnHover", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.FileInfoOnHover = defaults.FileInfoOnHover
	}},
	{"general", "language", func(value *preferences.Desktop, defaults preferences.Desktop) { value.Language = defaults.Language }},
	{"appearance", "theme", func(value *preferences.Desktop, defaults preferences.Desktop) { value.Theme = defaults.Theme }},
	{"appearance", "fontSize", func(value *preferences.Desktop, defaults preferences.Desktop) { value.FontSize = defaults.FontSize }},
	{"appearance", "numberFormat", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.NumberFormat = defaults.NumberFormat
	}},
	{"files", "row_size", func(value *preferences.Desktop, defaults preferences.Desktop) { value.RowSize = defaults.RowSize }},
	{"files", "tile_size", func(value *preferences.Desktop, defaults preferences.Desktop) { value.TileSize = defaults.TileSize }},
	{"files", "fileTableAlignment", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.FileTableAlignment = defaults.FileTableAlignment
	}},
	{"files", "hidden", func(value *preferences.Desktop, defaults preferences.Desktop) { value.ShowHidden = defaults.ShowHidden }},
	{"file_actions", "confirm", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.ConfirmTrash = defaults.ConfirmTrash
	}},
	{"file_actions", "conflict", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.NameConflict = defaults.NameConflict
	}},
	{"file_actions", "internalDrop", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.InternalDrop = defaults.InternalDrop
	}},
	{"terminal", "terminal.position", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Position = defaults.Terminal.Position
	}},
	{"terminal", "terminal.shell", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Shell = defaults.Terminal.Shell
	}},
	{"terminal", "terminal.directory", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Directory = defaults.Terminal.Directory
	}},
	{"terminal", "terminal.theme", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Theme = defaults.Terminal.Theme
	}},
	{"terminal", "terminal.font", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Font = defaults.Terminal.Font
	}},
	{"terminal", "terminal.fontSize", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.FontSize = defaults.Terminal.FontSize
	}},
	{"terminal", "terminal.lineHeight", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.LineHeight = defaults.Terminal.LineHeight
	}},
	{"terminal", "terminal.cellWidth", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.CellWidth = defaults.Terminal.CellWidth
	}},
	{"terminal", "terminal.scrollSpeed", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.ScrollSpeed = defaults.Terminal.ScrollSpeed
	}},
	{"terminal", "terminal.copySelect", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.CopySelect = defaults.Terminal.CopySelect
	}},
	{"terminal", "terminal.cursor", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Cursor = defaults.Terminal.Cursor
	}},
	{"terminal", "terminal.blink", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Blink = defaults.Terminal.Blink
	}},
	{"terminal", "terminal.scrollback", func(value *preferences.Desktop, defaults preferences.Desktop) {
		value.Terminal.Scrollback = defaults.Terminal.Scrollback
	}},
}

var settingsRestoreIcon = outlineIcon(`<path d="M4 4v6h6M4 10a8 8 0 1 1 1.8 7.5"/>`)

func (d *Desktop) settingsResetBusy() bool {
	if d.closing || d.pluginUI.settings.busy || d.cache.busy ||
		d.ignoreEditor.global.busy || d.palettes.writeDone != nil || d.remote.host.busy ||
		d.pluginUI.busy || d.remote.plugins.busy {
		return true
	}
	if draft := d.pluginUI.settings.unityDraft; draft != nil && draft.projectBusy {
		return true
	}
	for _, draft := range d.pluginUI.settings.historyDrafts {
		if draft.busy {
			return true
		}
	}
	return false
}

func (d *Desktop) settingsResetScope(page string) []settingsReset {
	if page == "" {
		page = "general"
	}
	for _, group := range settingsGroups {
		if group.id != page {
			continue
		}
		var jobs []settingsReset
		for _, child := range d.settingsPages(group) {
			jobs = append(jobs, d.settingsResetJobs(child.id, "")...)
		}
		return jobs
	}
	return d.settingsResetJobs(page, "")
}

func (d *Desktop) settingsResetJobs(page, key string) []settingsReset {
	if d.runtime == nil || d.runtime.DesktopSettings == nil {
		return nil
	}
	before, readErr := d.runtime.DesktopSettings.Snapshot()
	if page == "shortcuts" {
		if readErr != nil || before.Shortcuts == nil || key != "" && !before.Shortcuts.Has(key) {
			return nil
		}
		update := shortcuts.Patch{ResetAll: key == ""}
		if key != "" {
			update.Reset = []string{key}
		}
		return []settingsReset{func(ctx context.Context) (func(), error) {
			_, err := d.runtime.DesktopSettings.Configure(ctx, preferences.DesktopPatch{Shortcuts: &update})
			return nil, err
		}}
	}
	next := before
	defaults := preferences.DefaultDesktop()
	var jobs []settingsReset
	for _, field := range desktopDefaultFields {
		if (page == "" || field.page == page) && (key == "" || key == field.key) {
			field.restore(&next, defaults)
		}
	}
	if next != before && readErr == nil {
		patch := preferences.DesktopChanges(before, next)
		jobs = append(jobs, func(ctx context.Context) (func(), error) {
			_, err := d.runtime.DesktopSettings.Configure(ctx, patch)
			return nil, err
		})
	}
	switch {
	case (page == "files" && key == "") || key == "foldersFirst":
		if d.settings.Sort.FoldersFirst != library.DefaultSort().FoldersFirst {
			jobs = append(jobs, d.restoreFoldersFirst)
		}
	case page == "cache" || slices.Contains(cacheDefaultKeys, key):
		if job := d.cacheSettingsReset(key); job != nil {
			jobs = append(jobs, job)
		}
	case page == "icons":
		if job := d.iconSettingsReset(key); job != nil {
			jobs = append(jobs, job)
		}
	case page == "ignored":
		if job := d.globalIgnoreReset(key); job != nil {
			jobs = append(jobs, job)
		}
	case page == "remote_host":
		if job := d.remotePolicyReset(key); job != nil {
			jobs = append(jobs, job)
		}
	case page == "plugin_overview":
		if job := d.pluginSettingsReset(); job != nil {
			jobs = append(jobs, job)
		}
	case page == "history":
		if d.remote.active == "" {
			for _, provider := range settingsHistoryProviders {
				if d.settingsProviderInstalled(provider) && (key == "" || key == provider+".visible_count") {
					jobs = append(jobs, d.providerSettingsResets(provider, "history.visible_count")...)
				}
			}
		}
	case page == "thumbnails" || page == "unity":
		provider := settingsPageProvider(page)
		if d.remote.active == "" && d.settingsProviderInstalled(provider) {
			jobs = append(jobs, d.providerSettingsResets(provider, key)...)
		}
	}
	if page == "appearance" || key == "palette.light" || key == "palette.dark" {
		if job := d.paletteSettingsReset(key); job != nil {
			jobs = append(jobs, job)
		}
	}
	return jobs
}

func (d *Desktop) runSettingsReset(jobs []settingsReset) {
	if len(jobs) == 0 || d.settingsResetBusy() {
		return
	}
	state := &d.pluginUI.settings
	done := make(chan struct{})
	state.busy, state.writeDone, state.resetErr = true, done, nil
	go func() {
		defer close(done)
		var publish []func()
		var problem error
		for _, job := range jobs {
			if d.context.Err() != nil {
				break
			}
			apply, err := job(d.context)
			problem = errors.Join(problem, err)
			if err == nil && apply != nil {
				publish = append(publish, apply)
			}
		}
		d.window.Update(func() {
			state.busy, state.writeDone, state.resetErr = false, nil, problem
			if !d.closing {
				for _, apply := range publish {
					apply()
				}
				d.reloadSettings()
				d.savePendingFileSizes()
			}
		})
	}()
}

func (d *Desktop) settingsResetButton(c *ui.Context, label, page, key string) ui.Element {
	jobs := d.settingsResetJobs(page, key)
	if len(jobs) == 0 {
		return ui.Box(c.Key("restore-default")).Size(settingsResetSize, settingsResetSize).Shrink(0).PassThrough()
	}
	label = fmt.Sprintf(settingsLabel(c, "settings.reset_entry"), label)
	disabled := d.settingsResetBusy()
	colors := paletteColors(c)
	ink := colors.text
	button := ui.ButtonBase(c.Key("restore-default")).Size(settingsResetSize, settingsResetSize).Shrink(0).Center().Radius(4).
		Label(label).Tooltip(label).Disabled(disabled).DimDisabled(false)
	if disabled {
		ink = colors.disabled
	} else if button.Hovered() || button.Pressed() {
		button.Background(colors.hover)
	}
	return button.Children(func() {
		ui.Icon(c, settingsRestoreIcon).Size(15, 15).TextColor(ink).PassThrough()
	}).OnClick(func() { d.runSettingsReset(d.settingsResetJobs(page, key)) })
}

func (d *Desktop) restoreFoldersFirst(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	err := d.store.SetFoldersFirst(library.DefaultSort().FoldersFirst)
	return func() {
		d.settings.Sort = d.store.Snapshot().Sort
		d.refreshPanes()
	}, err
}

var cacheDefaultKeys = []string{"cacheLimit", "auto_cleanup", "cache_cleanup_interval"}

func (d *Desktop) cacheSettingsReset(key string) settingsReset {
	cache := d.runtime.Thumbnails
	if cache == nil {
		return nil
	}
	defaults := thumbnails.DefaultPolicy()
	apply := func(policy thumbnails.Policy) thumbnails.Policy {
		if key == "" || key == "cacheLimit" {
			policy.QuotaBytes = defaults.QuotaBytes
		}
		if key == "" || key == "auto_cleanup" {
			policy.AutoCleanup = defaults.AutoCleanup
		}
		if key == "" || key == "cache_cleanup_interval" {
			policy.IntervalSeconds = defaults.IntervalSeconds
		}
		return policy
	}
	if current := cache.Policy(); apply(current) == current && (key != "" || cache.PolicyError() == nil) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		return nil, cache.UpdatePolicy(ctx, apply)
	}
}

func (d *Desktop) iconSettingsReset(key string) settingsReset {
	store := d.runtime.Icons
	if store == nil {
		return nil
	}
	if key == "" {
		value, err := store.Snapshot()
		if len(value.Overrides) == 0 && err == nil {
			return nil
		}
	} else if _, ok := store.Lookup(key); !ok {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		_, err := store.Set(ctx, key, "")
		return func() { d.pluginUI.iconsProblem = nil }, err
	}
}

func (d *Desktop) paletteSettingsReset(key string) settingsReset {
	value, defaults := d.palettes.values, preferences.DefaultPaletteSettings()
	if d.palettes.err != nil || value.LightID == "" {
		return nil
	}
	if key == "" || key == "palette.light" {
		value.LightID = defaults.LightID
	}
	if key == "" || key == "palette.dark" {
		value.DarkID = defaults.DarkID
	}
	if value.LightID == d.palettes.values.LightID && value.DarkID == d.palettes.values.DarkID {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		saved, err := persistPaletteSettings(ctx, d.stateDir, value)
		return func() {
			d.applyPaletteSettings(saved)
			d.refreshActiveArtboardTheme()
		}, err
	}
}

func (d *Desktop) globalIgnoreReset(key string) settingsReset {
	store := d.runtime.Ignores
	if store == nil {
		return nil
	}
	defaults := library.DefaultGlobalIgnores()
	use := key == "" || key == "ignore.use_gitignore"
	patterns := key == "" || key == "ignored.rules"
	apply := func(value library.GlobalIgnores) library.GlobalIgnores {
		if use {
			value.UseGitIgnore = defaults.UseGitIgnore
		}
		if patterns {
			value.Patterns = slices.Clone(defaults.Patterns)
		}
		return value
	}
	saved := store.Snapshot()
	current := saved
	if draft := &d.ignoreEditor.global; draft.dirty {
		current = draft.value
	}
	if sameGlobalIgnores(current, apply(current)) && (key != "" || sameGlobalIgnores(saved, apply(saved))) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		current := store.Snapshot()
		next := apply(current)
		if !sameGlobalIgnores(current, next) {
			next.Revision = library.NextIgnoreRevision(current.Revision)
			if err := d.runtime.ReplaceGlobalIgnores(ctx, next); err != nil {
				return nil, err
			}
		}
		return func() { d.syncGlobalIgnores(store.Snapshot(), use, patterns) }, nil
	}
}
