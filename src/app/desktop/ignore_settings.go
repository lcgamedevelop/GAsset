package desktop

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const ignorePageSize = 12

type ignoreDraft[T any] struct {
	saved T
	value T
	dirty bool
	busy  bool
	err   error
}

type ignoreSettingsState struct {
	global       ignoreDraft[library.GlobalIgnores]
	local        ignoreDraft[library.WorkspaceIgnores]
	session      *library.Session
	workspace    string
	root         string
	directory    string
	pathDraft    string
	globalPage   int
	localPage    int
	pathPage     int
	byDirectory  bool
	globalClosed bool
	localClosed  bool
	localChanged bool
}

func (d *Desktop) openIgnoreSettings(pane *browser) {
	d.navigateSettingsPage("ignored", func() {
		d.ignoreEditor.workspace = pane.workspaceID
		d.pluginUI.show = true
	})
}

func (d *Desktop) toggleIgnoredPath(pane *browser, entry library.Entry) {
	session := d.paneSession(pane)
	if session == nil || d.closing || entry.Relative == "" || entry.Relative == "." {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		d.report(err)
		return
	}
	go func() {
		defer end()
		ctx := session.Context
		rules, err := session.WorkspaceIgnores(ctx)
		managedByPattern := false
		if err == nil {
			before := len(rules.Paths)
			rules.Paths = slices.DeleteFunc(rules.Paths, func(rule library.IgnorePath) bool {
				return rule.RootID == entry.RootID &&
					(rule.Path == entry.Relative || strings.HasPrefix(entry.Relative, rule.Path+"/"))
			})
			managedByPattern = len(rules.Paths) == before && entry.Ignored
			if !managedByPattern {
				if len(rules.Paths) == before {
					rules.Paths = append(rules.Paths, library.IgnorePath{RootID: entry.RootID, Path: entry.Relative})
				}
				rules.Revision = library.NextIgnoreRevision(rules.Revision)
				err = session.ReplaceWorkspaceIgnores(ctx, rules)
			}
		}
		d.window.Update(func() {
			if d.closing || d.paneSession(pane) != session {
				return
			}
			d.report(err)
			if managedByPattern {
				d.openIgnoreSettings(pane)
			} else if err == nil && d.ignoreEditor.session == session &&
				!d.ignoreEditor.local.dirty && !d.ignoreEditor.local.busy {
				d.loadLocalIgnores(session)
			}
		})
	}()
}

func (d *Desktop) ignoreSettings(c *ui.Context) {
	if d.runtime == nil || d.runtime.Ignores == nil {
		return
	}
	s := &d.ignoreEditor
	if !s.global.busy {
		d.syncGlobalIgnores(d.runtime.Ignores.Snapshot(), false, false)
	}
	ui.Column(c).FillWidth().MinWidth(0).Padding(12, 0).Gap(6).Children(func() {
		d.ignoreSectionHeader(c.Key("ignore-global-section"), appLabel(c, "ignore.section.global"), &s.globalClosed)
		if !s.globalClosed {
			d.globalIgnoreSettings(c)
		}
		ignoreSeparator(c)
		d.localIgnoreSettings(c.Key("local-rules"))
		ignoreSeparator(c)
	})
}

func (d *Desktop) globalIgnoreSettings(c *ui.Context) {
	s := &d.ignoreEditor
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, appLabel(c, "ignore.all_workspaces")).TextColor(c.Theme().TextMuted).Wrap()
		label := appLabel(c, "ignore.use_gitignore")
		d.settingsPropertyRow(c.Key("settings-field-ignore.use_gitignore"), "ignored", "ignore.use_gitignore", label, "", func() {
			ui.Checkbox(c.Key("ignore-use-gitignore"), &s.global.value.UseGitIgnore, "").Label(label).
				Disabled(s.global.busy || d.pluginUI.settings.busy).OnChange(func() { s.global.dirty = true })
		})
		ui.Text(c, appLabel(c, "ignore.platform_defaults")).TextColor(c.Theme().TextMuted).Wrap()
		ui.Text(c, strings.Join(s.global.value.PlatformPatterns, "  ")).TextColor(c.Theme().TextMuted).Wrap()
		ignoreSaveRow(c.Key("ignore-global"), &s.global, func() {
			s.global = ignoreDraft[library.GlobalIgnores]{}
			d.syncGlobalIgnores(d.runtime.Ignores.Snapshot(), false, false)
		}, d.saveGlobalIgnores)
		rows := &s.global.value.Patterns
		indexes := make([]int, len(*rows))
		for i := range indexes {
			indexes[i] = i
		}
		d.ignorePatterns(c.Key("global-rules"), &s.globalPage, indexes, len(*rows), s.global.busy || d.pluginUI.settings.busy,
			d.pluginUI.settings.focusedField == "ignored.rules",
			func() { d.settingsResetButton(c, appLabel(c, "ignore.patterns"), "ignored", "ignored.rules") },
			func(index int) *string { return &(*rows)[index] }, func() {
				*rows = append(*rows, "")
				s.global.dirty = true
			}, func(index int) {
				*rows = slices.Delete(*rows, index, index+1)
				s.global.dirty = true
			}, func(i, j int) {
				(*rows)[i], (*rows)[j] = (*rows)[j], (*rows)[i]
				s.global.dirty = true
			}, func() { s.global.dirty = true })
	})
}

func (d *Desktop) ignoreSectionHeader(c *ui.Context, title string, closed *bool) {
	role := "down"
	if *closed {
		role = "right"
	}
	shellRowWithIcon(c, title, false, c.Theme().TextMuted, func() { d.applicationIcon(c, role, 16) }).MinWidth(0).Clip().Tooltip(title).Height(34).Padding(0, 0).
		OnClick(func() { *closed = !*closed })
}

func ignoreSeparator(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
}

func ignoreSaveRow[T any](c *ui.Context, draft *ignoreDraft[T], reload, save func()) {
	key := "ignore.saved"
	if draft.dirty {
		key = "ignore.unsaved"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		settingsLine(c, appLabel(c, key)).TextColor(c.Theme().TextMuted).Grow(1)
		settingsFlatButton(c.Key("ignore-discard"), settingsLabel(c, "settings.discard_changes"), nil).
			Disabled(draft.busy || !draft.dirty && draft.err == nil).OnClick(reload)
		settingsPrimaryButton(c.Key("ignore-save"), appLabel(c, "save")).Disabled(draft.busy || !draft.dirty).OnClick(save)
	})
	if draft.err != nil {
		ui.Text(c, draft.err.Error()).TextColor(c.Theme().Danger).Wrap()
	}
}

func (d *Desktop) saveGlobalIgnores() {
	s := &d.ignoreEditor.global
	if s.busy || d.pluginUI.settings.busy || d.closing {
		return
	}
	s.busy = true
	next := s.value
	next.Revision = library.NextIgnoreRevision(next.Revision)
	next.Patterns = slices.Clone(next.Patterns)
	go func() {
		err := d.runtime.ReplaceGlobalIgnores(d.context, next)
		d.window.Update(func() {
			s.busy, s.err = false, err
			if err == nil {
				s.dirty = false
			}
		})
	}()
}

func sameGlobalIgnores(a, b library.GlobalIgnores) bool {
	return a.UseGitIgnore == b.UseGitIgnore && slices.Equal(a.Patterns, b.Patterns)
}

func (d *Desktop) syncGlobalIgnores(value library.GlobalIgnores, restoreUse, restorePatterns bool) {
	draft := &d.ignoreEditor.global
	if value.Revision == draft.saved.Revision && !restoreUse && !restorePatterns {
		return
	}
	if !draft.dirty || restoreUse || draft.value.UseGitIgnore == draft.saved.UseGitIgnore {
		draft.value.UseGitIgnore = value.UseGitIgnore
	}
	if !draft.dirty || restorePatterns || slices.Equal(draft.value.Patterns, draft.saved.Patterns) {
		draft.value.Patterns = slices.Clone(value.Patterns)
	}
	draft.saved = value
	draft.value.Revision, draft.value.PlatformPatterns = value.Revision, value.PlatformPatterns
	draft.dirty = !sameGlobalIgnores(draft.value, value)
}

func (d *Desktop) localIgnoreSettings(c *ui.Context) {
	s := &d.ignoreEditor
	session := d.session
	if s.workspace != "" {
		session = d.readyWorkspaceSession(s.workspace)
	}
	if session == nil || d.readyWorkspaceSession(session.Workspace.ID) != session {
		d.ignoreSectionHeader(c.Key("ignore-local-section"), appLabel(c, "ignore.section.workspace"), &s.localClosed)
		if !s.localClosed {
			ui.Text(c, appLabel(c, "ignore.workspace_required")).TextColor(c.Theme().TextMuted).Wrap()
		}
		return
	}
	d.ignoreSectionHeader(c.Key("ignore-local-section"), appLabel(c, "ignore.section.workspace")+" · "+session.Workspace.Name, &s.localClosed)
	if s.localClosed {
		return
	}
	if len(session.Workspace.Roots) > 0 {
		ui.Text(c, session.Workspace.Roots[0].Path).TextColor(c.Theme().TextMuted).Wrap()
	}
	if s.session != session {
		s.session = session
		s.localPage, s.pathPage, s.root, s.directory, s.pathDraft = 0, 0, "", "", ""
		if len(session.Workspace.Roots) > 0 {
			s.root = session.Workspace.Roots[0].ID
		} else {
			s.byDirectory = false
		}
		d.loadLocalIgnores(session)
	} else if s.localChanged && !s.local.busy {
		d.refreshLocalIgnores(session, true)
	}
	if s.local.value.Revision == "" && s.local.busy {
		ui.Text(c, appLabel(c, "ignore.loading")).TextColor(c.Theme().TextMuted)
		return
	}
	scope := "ignore.scope.workspace"
	if s.byDirectory {
		scope = "ignore.scope.directory"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.MenuButton(c.Key("ignore-scope"), appLabel(c, scope), func(menu *ui.Menu) {
			for _, value := range []bool{false, true} {
				label := "ignore.scope.workspace"
				if value {
					label = "ignore.scope.directory"
				}
				if menu.Item(appLabel(c, label)).Checked(s.byDirectory == value).Chosen() {
					s.byDirectory, s.localPage, s.pathPage = value, 0, 0
				}
			}
		}).Width(180 * settingsScale(c)).Disabled(s.local.busy || len(session.Workspace.Roots) == 0)
	})
	ui.Text(c, appLabel(c, "ignore.workspace_hint")).TextColor(c.Theme().TextMuted).Wrap()
	if s.byDirectory {
		d.ignoreDirectoryControls(c, session)
	}
	ignoreSaveRow(c.Key("ignore-local"), &s.local, func() { d.loadLocalIgnores(session) }, func() { d.saveLocalIgnores(session) })
	rows := &s.local.value.Patterns
	var indexes []int
	for i, row := range *rows {
		if !s.byDirectory && row.RootID == "" || s.byDirectory && row.RootID == s.root && row.Directory == s.directory {
			indexes = append(indexes, i)
		}
	}
	d.ignorePatterns(c.Key("scope-patterns"), &s.localPage, indexes, len(*rows), s.local.busy, false, nil,
		func(index int) *string { return &(*rows)[index].Pattern }, func() {
			row := library.IgnorePattern{}
			if s.byDirectory {
				row.RootID, row.Directory = s.root, s.directory
			}
			*rows = append(*rows, row)
			s.local.dirty = true
		}, func(index int) {
			*rows = slices.Delete(*rows, index, index+1)
			s.local.dirty = true
		}, func(i, j int) {
			(*rows)[i], (*rows)[j] = (*rows)[j], (*rows)[i]
			s.local.dirty = true
		}, func() { s.local.dirty = true })
	if len(session.Workspace.Roots) > 0 {
		d.ignorePathControls(c, session)
	}
}

func (d *Desktop) loadLocalIgnores(session *library.Session) {
	d.refreshLocalIgnores(session, false)
}

func (d *Desktop) refreshLocalIgnores(session *library.Session, keepDraft bool) {
	s := &d.ignoreEditor
	s.localChanged = false
	if !keepDraft {
		s.local = ignoreDraft[library.WorkspaceIgnores]{}
	}
	s.local.busy = true
	end, err := session.BeginWork()
	if err != nil {
		s.local.busy, s.local.err = false, err
		return
	}
	go func() {
		defer end()
		value, err := session.WorkspaceIgnores(session.Context)
		d.window.Update(func() {
			if s.session == session && !d.closing {
				s.local.busy, s.local.err = false, err
				if err == nil {
					current := value
					current.Patterns, current.Paths = slices.Clone(value.Patterns), slices.Clone(value.Paths)
					if keepDraft && s.local.dirty {
						if !slices.Equal(s.local.value.Patterns, s.local.saved.Patterns) {
							current.Patterns = s.local.value.Patterns
						}
						if !slices.Equal(s.local.value.Paths, s.local.saved.Paths) {
							current.Paths = s.local.value.Paths
						}
					}
					s.local.saved, s.local.value = value, current
					s.local.dirty = !slices.Equal(value.Patterns, current.Patterns) || !slices.Equal(value.Paths, current.Paths)
				}
			}
		})
	}()
}

func (d *Desktop) saveLocalIgnores(session *library.Session) {
	s := &d.ignoreEditor
	end, err := session.BeginWork()
	if err != nil {
		s.local.err = err
		return
	}
	s.local.busy = true
	next := s.local.value
	next.Revision = library.NextIgnoreRevision(next.Revision)
	next.Patterns, next.Paths = slices.Clone(next.Patterns), slices.Clone(next.Paths)
	go func() {
		defer end()
		err := session.ReplaceWorkspaceIgnores(session.Context, next)
		if err == nil {
			next, err = session.WorkspaceIgnores(session.Context)
		}
		d.window.Update(func() {
			if s.session == session {
				s.local.busy, s.local.err = false, err
				if err == nil {
					s.local.saved = next
					s.local.value, s.local.dirty = next, false
					s.local.value.Patterns, s.local.value.Paths = slices.Clone(next.Patterns), slices.Clone(next.Paths)
				}
			}
		})
	}()
}

func (d *Desktop) ignorePatterns(c *ui.Context, page *int, indexes []int, total int, disabled, highlighted bool, restore func(),
	pattern func(int) *string, add func(), remove func(int), move func(int, int), edit func()) {
	ignoreSeparator(c)
	settingsFieldRow(c.Key("patterns-header"), appLabel(c, "ignore.patterns"), appLabel(c, "ignore.pattern.hint"),
		settingsPropertyWidth(c), highlighted, func() {
			if restore != nil {
				restore()
			}
			settingsFlatButton(c.Key("ignore-pattern-add"), appLabel(c, "ignore.pattern.add"), func() { d.applicationIcon(c, "plus", 16) }).
				Disabled(disabled || total >= library.MaxIgnoreRules).OnClick(func() {
				add()
				*page = len(indexes) / ignorePageSize
			})
		})
	if len(indexes) == 0 {
		ui.Text(c, appLabel(c, "ignore.pattern.empty")).TextColor(c.Theme().TextMuted).Wrap()
		return
	}
	*page = min(*page, (len(indexes)-1)/ignorePageSize)
	first := *page * ignorePageSize
	for slot := first; slot < min(len(indexes), first+ignorePageSize); slot++ {
		index := indexes[slot]
		row := c.Key("rule-" + strconv.Itoa(index))
		ui.Row(row).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			settingsLine(row, strconv.Itoa(slot+1)).Width(24 * settingsScale(c)).TextColor(c.Theme().TextMuted)
			ui.TextInput(row.Key("ignore-pattern-"+strconv.Itoa(index)), pattern(index)).
				Placeholder(appLabel(row, "ignore.pattern.placeholder")).Disabled(disabled).MinWidth(40).Grow(1).OnChange(edit)
			d.settingsActionIcon(row.Key("ignore-pattern-up"), "up", appLabel(row, "ignore.move_up")).
				Disabled(disabled || slot == 0).OnClick(func() { move(index, indexes[slot-1]); *page = (slot - 1) / ignorePageSize })
			settingsToolIcon(row.Key("ignore-pattern-down"), ignoreDownIcon, appLabel(row, "ignore.move_down")).
				Disabled(disabled || slot == len(indexes)-1).OnClick(func() { move(index, indexes[slot+1]); *page = (slot + 1) / ignorePageSize })
			settingsFlatButton(row.Key("ignore-pattern-remove"), appLabel(row, "ignore.remove"), nil).
				Disabled(disabled).OnClick(func() { remove(index) })
		})
	}
	ignorePagination(c, page, len(indexes), disabled)
}

var ignoreDownIcon = outlineIcon(`<path d="M12 4v16m-6-6 6 6 6-6"/>`)

func ignorePagination(c *ui.Context, page *int, count int, disabled bool) {
	if count <= ignorePageSize {
		return
	}
	pages := (count + ignorePageSize - 1) / ignorePageSize
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		settingsLine(c, fmt.Sprintf("%d / %d · %d", *page+1, pages, count)).Grow(1).TextColor(c.Theme().TextMuted)
		settingsButton(c, appLabel(c, "page.previous")).Disabled(disabled || *page == 0).OnClick(func() { *page-- })
		settingsButton(c, appLabel(c, "page.next")).Disabled(disabled || *page+1 == pages).OnClick(func() { *page++ })
	})
}

func (d *Desktop) ignoreDirectoryControls(c *ui.Context, session *library.Session) {
	s := &d.ignoreEditor
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ignoreRootSelector(c, session.Workspace.Roots, s.root, s.local.busy, func(root string) {
			s.root, s.directory, s.pathDraft, s.pathPage, s.localPage = root, "", "", 0, 0
		})
		ui.TextInput(c.Key("ignore-directory-path"), &s.pathDraft).Grow(1).MinWidth(36).
			Placeholder(appLabel(c, "ignore.directory.placeholder")).Disabled(s.local.busy)
		settingsButton(c.Key("ignore-directory-open"), appLabel(c, "ignore.directory.open")).Disabled(s.local.busy).
			OnClick(func() {
				root, input := s.root, s.pathDraft
				d.checkIgnoreDirectory(session, root, input)
			})
		d.settingsActionIcon(c.Key("ignore-directory-browse"), "folder", appLabel(c, "ignore.choose_directory")).
			Disabled(s.local.busy).OnClick(func() { d.pickIgnoreLocation(session, true, true) })
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		settingsLine(c, appLabel(c, "ignore.directory.current")).TextColor(c.Theme().TextMuted)
		settingsLine(c, "/"+s.directory).Grow(1)
		label := appLabel(c, "ignore.scope.directory")
		ui.MenuButton(c.Key("ignore-directory-configs"), label, func(menu *ui.Menu) {
			seen := make(map[[2]string]bool)
			choice := func(root, directory string) {
				key := [2]string{root, directory}
				if root == "" || seen[key] || !slices.ContainsFunc(session.Workspace.Roots, func(entry library.Root) bool { return entry.ID == root }) {
					return
				}
				seen[key] = true
				if menu.Item("/" + directory).ID(root + "/" + directory).Checked(root == s.root && directory == s.directory).Chosen() {
					s.root, s.directory, s.pathDraft = root, directory, directory
					s.pathPage, s.localPage = 0, 0
				}
			}
			for _, rule := range s.local.value.Patterns {
				choice(rule.RootID, rule.Directory)
			}
			for _, rule := range s.local.value.Paths {
				if rule.Directory != "" {
					choice(rule.RootID, rule.Directory)
				}
			}
		}).MinWidth(0).Shrink(1).Clip().Tooltip(label).Disabled(s.local.busy)
	})
	ui.Text(c, appLabel(c, "ignore.directory.hint")).TextColor(c.Theme().TextMuted).Wrap()
}

func ignoreRootSelector(c *ui.Context, roots []library.Root, current string, disabled bool, choose func(string)) {
	label := ""
	for _, root := range roots {
		if root.ID == current {
			label = root.Label()
			break
		}
	}
	ui.MenuButton(c.Key("ignore-directory-root"), label, func(menu *ui.Menu) {
		for _, root := range roots {
			if menu.Item(root.Label()).ID(root.ID).Checked(root.ID == current).Chosen() {
				choose(root.ID)
			}
		}
	}).Width(156).MinWidth(0).Shrink(1).Clip().Tooltip(label).Disabled(disabled)
}

func (d *Desktop) checkIgnoreDirectory(session *library.Session, root, input string) {
	s := &d.ignoreEditor
	if strings.TrimSpace(input) == "" {
		input = "."
	}
	s.local.busy = true
	go func() {
		value, err := session.ResolveFolder(session.Context, root, input)
		d.window.Update(func() {
			if s.session == session {
				s.local.busy, s.local.err = false, err
				if err == nil {
					d.setIgnoreDirectory(value)
				}
			}
		})
	}()
}

func (d *Desktop) setIgnoreDirectory(location library.MountedFolder) {
	s := &d.ignoreEditor
	relative := location.Relative
	if relative == "." {
		relative = ""
	}
	s.root, s.directory, s.pathDraft = location.RootID, relative, relative
	s.localPage, s.pathPage = 0, 0
}

func (d *Desktop) ignorePathControls(c *ui.Context, session *library.Session) {
	s := &d.ignoreEditor
	rows := &s.local.value.Paths
	ignoreSeparator(c)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, appLabel(c, "ignore.paths")).Wrap().Grow(1).MinWidth(40)
		settingsFlatButton(c.Key("ignore-path-add"), appLabel(c, "ignore.add"), func() { d.applicationIcon(c, "plus", 16) }).
			Disabled(s.local.busy || len(*rows) >= library.MaxIgnoreRules).
			OnClick(func() {
				row := library.IgnorePath{RootID: session.Workspace.Roots[0].ID}
				if s.byDirectory {
					row.RootID, row.Directory = s.root, s.directory
				}
				d.appendIgnorePath(row)
			})
		settingsFlatButton(c.Key("ignore-choose-file"), appLabel(c, "ignore.choose_file"), func() { d.applicationIcon(c, "file", 16) }).Disabled(s.local.busy).
			OnClick(func() { d.pickIgnoreLocation(session, false, false) })
		settingsFlatButton(c.Key("ignore-choose-folder"), appLabel(c, "ignore.choose_directory"), func() { d.applicationIcon(c, "folder", 16) }).Disabled(s.local.busy).
			OnClick(func() { d.pickIgnoreLocation(session, true, false) })
	})
	ui.Text(c, appLabel(c, "ignore.path.hint")).FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
	drop := ui.Column(c.Key("ignore-path-drop")).FillWidth().Padding(6).Gap(4)
	if values := drop.DroppedFiles(); len(values) > 0 && !s.local.busy {
		d.addIgnorePaths(session, values)
	}
	var indexes []int
	for i, row := range *rows {
		if !s.byDirectory && row.Directory == "" || s.byDirectory && row.RootID == s.root && row.Directory == s.directory {
			indexes = append(indexes, i)
		}
	}
	s.pathPage = min(s.pathPage, max(0, (len(indexes)-1)/ignorePageSize))
	first := s.pathPage * ignorePageSize
	drop.Children(func() {
		for _, index := range indexes[first:min(len(indexes), first+ignorePageSize)] {
			row := &(*rows)[index]
			ctx := c.Key("path-" + strconv.Itoa(index))
			ui.Row(ctx).AlignItems(ui.Center).Gap(6).FillWidth().Children(func() {
				if !s.byDirectory {
					ignoreRootSelector(ctx, session.Workspace.Roots, row.RootID, s.local.busy, func(root string) {
						row.RootID = root
						s.local.dirty = true
					})
				}
				value := row.Path
				if row.Directory != "" {
					value = strings.TrimPrefix(value, row.Directory+"/")
				}
				ui.TextInput(ctx.Key("ignore-path"), &value).Grow(1).MinWidth(40).
					Placeholder(appLabel(ctx, "ignore.path.placeholder")).Disabled(s.local.busy).
					OnChange(func() {
						row.Path = value
						if row.Directory != "" {
							row.Path = row.Directory + "/" + value
						}
						s.local.dirty = true
					})
				settingsButton(ctx, appLabel(ctx, "ignore.remove")).Disabled(s.local.busy).OnClick(func() {
					*rows = slices.Delete(*rows, index, index+1)
					s.local.dirty = true
				})
			})
		}
		ui.Text(c, appLabel(c, "ignore.drop_hint")).FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
	})
	ignorePagination(c, &s.pathPage, len(indexes), s.local.busy)
}

func (d *Desktop) appendIgnorePath(row library.IgnorePath) {
	s := &d.ignoreEditor
	if len(s.local.value.Paths) < library.MaxIgnoreRules {
		pageRows := 0
		for _, item := range s.local.value.Paths {
			if !s.byDirectory && item.Directory == "" || s.byDirectory && item.RootID == s.root && item.Directory == s.directory {
				pageRows++
			}
		}
		s.pathPage = pageRows / ignorePageSize
		s.local.value.Paths = append(s.local.value.Paths, row)
		s.local.dirty = true
	}
}

func (d *Desktop) pickIgnoreLocation(session *library.Session, directory, scope bool) {
	go func() {
		label := "gasset.app.ignore.choose_file"
		if directory {
			label = "gasset.app.ignore.choose_directory"
		}
		values, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: d.window, Title: surfaceLabel(mygo.App.Locale(), label), Directory: directory,
		})
		d.window.Update(func() {
			s := &d.ignoreEditor
			if s.session != session || s.local.busy || session.Context.Err() != nil {
				return
			}
			if err != nil {
				s.local.err = err
			} else if len(values) > 0 && scope {
				d.checkIgnoreDirectory(session, s.root, values[0])
			} else if len(values) > 0 {
				d.addIgnorePaths(session, values)
			}
		})
	}()
}

func (d *Desktop) addIgnorePaths(session *library.Session, values []string) {
	s := &d.ignoreEditor
	root, directory, scoped := s.root, s.directory, s.byDirectory
	s.local.busy = true
	go func() {
		rows, err := ignorePathsFromPicker(session.Context, session.Workspace, values, root, directory, scoped)
		d.window.Update(func() {
			if s.session == session {
				s.local.busy, s.local.err = false, err
				for _, row := range rows {
					d.appendIgnorePath(row)
				}
			}
		})
	}()
}

func ignorePathsFromPicker(ctx context.Context, workspace library.Workspace, files []string, rootID, directory string, scoped bool) ([]library.IgnorePath, error) {
	var result []library.IgnorePath
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil {
			return nil, err
		}
		if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid ignore path: %s", filepath.Base(file))
		}
		var best library.Root
		var name string
		for _, root := range workspace.Roots {
			if scoped && root.ID != rootID {
				continue
			}
			relative, err := filepath.Rel(root.Path, resolved)
			if err != nil || !filepath.IsLocal(relative) || relative == "." || len(best.Path) >= len(root.Path) {
				continue
			}
			candidate := filepath.ToSlash(relative)
			if scoped && directory != "" && !strings.HasPrefix(candidate, directory+"/") {
				continue
			}
			if _, err := root.Resolve(candidate); err == nil {
				best, name = root, candidate
			}
		}
		if best.ID == "" {
			return nil, fmt.Errorf("path is outside the selected ignore scope: %s", path.Base(filepath.ToSlash(file)))
		}
		result = append(result, library.IgnorePath{RootID: best.ID, Path: name, Directory: directory})
	}
	return result, nil
}
