package desktop

import (
	"context"
	"errors"
	"math"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type pathRequest struct {
	rootID, input string
	historyIndex  int
	selection     fileColumnSelection
}

type pathCrumbLayout struct {
	browsePath, workspaceLabel string
	rootID                     string
	width, fontSize            float32
	mode                       explorerToolbarLayout
}

type pathCrumbScroll struct {
	layout pathCrumbLayout
	scroll ui.ScrollState
}

type pathNavigation struct {
	input        ui.Handle
	bar          ui.Handle
	editing      bool
	draft        string
	suggestions  []library.MountedFolder
	suggestToken uint64
	suggestStop  context.CancelFunc
	complete     bool
	requestToken uint64
	requestStop  context.CancelFunc
	failed       pathRequest
	diagnostic   string
}

func (p *pathNavigation) stopSuggestions() {
	p.suggestToken++
	if p.suggestStop != nil {
		p.suggestStop()
		p.suggestStop = nil
	}
	p.suggestions, p.complete = nil, false
}

func (p *pathNavigation) stopRequest() {
	p.requestToken++
	if p.requestStop != nil {
		p.requestStop()
		p.requestStop = nil
	}
}

func (p *pathNavigation) clear() {
	p.stopSuggestions()
	p.stopRequest()
	p.editing, p.draft, p.diagnostic = false, "", ""
}

func (d *Desktop) beginPathEdit(c *ui.Context, pane *browser) {
	root, ok := d.paneRoot(pane, pane.place.RootID)
	if !ok || pane.kind != "" || pane.allRoots {
		return
	}
	p := &pane.pathNav
	d.focusFilePane(pane)
	if !p.editing {
		p.clear()
		p.editing = true
		p.draft = filepath.Join(root.Path, filepath.FromSlash(pane.place.Directory))
		d.suggestPath(pane)
	}
	p.input.Focus(c)
}

func (d *Desktop) suggestPath(pane *browser) {
	p := &pane.pathNav
	p.stopSuggestions()
	if !p.editing || !d.pluginUI.settings.values.PathCompletion {
		return
	}
	session := d.paneSession(pane)
	if session == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(session.Context)
	p.suggestStop = cancel
	token, rootID, draft := p.suggestToken, pane.place.RootID, p.draft
	showHidden := d.pluginUI.settings.values.ShowHidden
	go func() {
		defer end()
		defer cancel()
		matches, err := session.BrowseFolderSuggestions(ctx, rootID, draft, showHidden)
		d.window.Update(func() {
			if d.closing || d.paneSession(pane) != session || p.suggestToken != token || !p.editing || p.draft != draft {
				return
			}
			p.suggestStop = nil
			if err == nil && d.pluginUI.settings.values.PathCompletion {
				p.suggestions = matches
				if p.complete {
					d.completePath(pane)
				}
			}
			p.complete = false
		})
	}()
}

func (d *Desktop) completePath(pane *browser) {
	p := &pane.pathNav
	if len(p.suggestions) == 0 {
		p.complete = p.suggestStop != nil
		return
	}
	p.draft = p.suggestions[0].Path
	d.suggestPath(pane)
}

func (d *Desktop) navigatePath(pane *browser, request pathRequest) {
	session := d.paneSession(pane)
	if session == nil || d.closing {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	p := &pane.pathNav
	p.stopSuggestions()
	p.stopRequest()
	p.diagnostic = ""
	ctx, cancel := context.WithCancel(session.Context)
	p.requestStop = cancel
	token := p.requestToken
	showHidden := d.pluginUI.settings.values.ShowHidden
	go func() {
		defer end()
		defer cancel()
		folder, err := session.ResolveBrowseFolder(ctx, request.rootID, request.input, showHidden)
		d.window.Update(func() {
			if d.closing || d.paneSession(pane) != session || p.requestToken != token {
				return
			}
			p.requestStop = nil
			if err != nil {
				p.failed, p.diagnostic = request, err.Error()
				return
			}
			d.commitPath(pane, folder, request)
		})
	}()
}

func visibleAncestor(ctx context.Context, session *library.Session, root, relative string) (library.MountedFolder, bool) {
	original := relative
	for {
		folder, err := session.ResolveBrowseFolder(ctx, root, relative, false)
		if !errors.Is(err, library.ErrBrowseHiddenFolder) || relative == "." {
			return folder, err == nil && relative != original
		}
		relative = path.Dir(relative)
	}
}

func (d *Desktop) commitPath(pane *browser, folder library.MountedFolder, request pathRequest) {
	place := library.ViewState{RootID: folder.RootID, Directory: folder.Relative, Mode: pane.place.Mode}
	pane.pathNav.clear()
	if request.historyIndex >= 0 {
		pane.historyPos = request.historyIndex
	} else if place != pane.place || pane.kind != "" || pane.allRoots {
		pane.history = append(pane.history[:pane.historyPos+1], place)
		pane.historyPos = len(pane.history) - 1
	}
	if place != pane.place || pane.kind != "" || pane.allRoots {
		d.setPlace(pane, place, request.selection)
	}
}

func (d *Desktop) toolbarPath(c *ui.Context, pane *browser, mode explorerToolbarLayout, width float32) {
	p := &pane.pathNav
	if d.fileToolbarShortcutActive(c, pane) {
		bindShortcut(c, "path", func() { d.beginPathEdit(c, pane) })
	}
	height := max(28, c.Theme().FontSize+8)
	if p.editing {
		edit := ui.TextInput(c.Key("path-input"), &p.draft).Bind(&p.input).
			Grow(1).MinWidth(0).Height(height).Label(filesLabel(c, "path.input")).
			OnChange(func() {
				p.stopRequest()
				p.diagnostic = ""
				d.suggestPath(pane)
			}).OnSubmit(func() {
			d.navigatePath(pane, pathRequest{rootID: pane.place.RootID, input: p.draft, historyIndex: -1})
		}).OnShortcut(0, ui.KeyEscape, func() {
			p.clear()
			if pane.fileKeys.results != nil {
				pane.fileKeys.results.Focus(c)
			} else {
				p.bar.Focus(c)
			}
		})
		if d.pluginUI.settings.values.PathCompletion {
			bindFocusedShortcut(c, edit, "complete_path", func() { d.completePath(pane) })
		}
		return
	}
	root, available := d.paneRoot(pane, pane.place.RootID)
	parts := []string{root.Label()}
	if pane.place.Directory != "." {
		parts = append(parts, strings.Split(pane.place.Directory, "/")...)
	}
	if pane.kind != "" {
		parts = []string{featureLabel(c, pane.collectionProvider, pane.collectionLabel)}
	}
	colors := paletteColors(c)
	bar := ui.Row(c.Key("path-bar")).Role(ui.RoleGroup).Bind(&p.bar).Grow(1).MinWidth(0).Height(height).Padding(0, 4).
		Gap(1).AlignItems(ui.Center).Background(colors.window).Border(1, colors.divider).Clip()
	if available && pane.kind == "" && !pane.allRoots {
		bar.Focusable().Label(filesLabel(c, "path.edit")).
			OnShortcut(0, ui.KeyEnter, func() { d.beginPathEdit(c, pane) })
		shortcutTooltip(c, bar, filesLabel(c, "path.edit"), "path")
		if bar.DoubleClicked() {
			d.beginPathEdit(c, pane)
		}
	}
	bar.Children(func() {
		if mode != explorerToolbarMinimal && available && pane.kind == "" && !pane.allRoots {
			mounts := filesLabel(c, "toolbar.mounts")
			explorerToolbarButton(c.Key("path-mounts"), d.customIcons(), mounts, "folder", 26, false).
				PopoverMenuButton(func(menu *ui.Menu) { d.pathMounts(menu, pane) })
		} else if mode != explorerToolbarMinimal {
			d.applicationIcon(c, "folder", 16)
		}
		prefix := ""
		if mode == explorerToolbarFull && pane.kind == "" && !pane.allRoots {
			if workspace, ok := d.workspaceByID(pane.workspaceID); ok && workspace.Name != parts[0] {
				prefix = workspace.Name
			}
		}
		layout := pathCrumbLayout{browsePath: pane.place.Directory, workspaceLabel: prefix,
			rootID: pane.place.RootID, width: width, fontSize: c.Theme().FontSize, mode: mode}
		var navigate func(int)
		if available && pane.kind == "" && !pane.allRoots {
			navigate = func(index int) {
				d.focusFilePane(pane)
				d.navigate(pane, pane.place.RootID, path.Join(parts[1:1+index]...))
			}
		}
		filePathCrumbs(c, parts, layout, height, navigate)
	})
}

func filePathCrumbs(c *ui.Context, parts []string, layout pathCrumbLayout, height float32, navigate func(int)) {
	colors := paletteColors(c)
	view := ui.ScrollHorizontal(c.Key("path-scroll")).Role(ui.RoleNavigation).
		Width(0).MinWidth(0).Grow(1).Height(height - 2).Gap(1).AlignItems(ui.Center).Scrollbars(false)
	state := ui.Local(view, "path-scroll", func() pathCrumbScroll { return pathCrumbScroll{} })
	if state.layout != layout {
		state.layout = layout
		state.scroll.X = math.MaxFloat32
	}
	view.TrackScroll(&state.scroll).Children(func() {
		if layout.workspaceLabel != "" {
			ui.Text(c, layout.workspaceLabel+" ›").SingleLine().Shrink(0).TextColor(colors.muted)
		}
		for index, label := range parts {
			var crumb ui.Element
			if navigate != nil {
				crumb = ui.ButtonBase(c.Key(index)).Role(ui.RoleLink).Label(label).
					OnClick(func() { navigate(index) })
			} else {
				crumb = ui.Row(c.Key(index)).Center().Role(ui.RoleText).Label(label)
			}
			crumb.Padding(0, 11).Height(height - 2).Shrink(0).Radius(4)
			if index == len(parts)-1 {
				if layout.mode == explorerToolbarMinimal {
					crumb.Padding(0, 4)
				}
				crumb.Background(colors.selected).Current(ui.CurrentPage)
			} else if crumb.Hovered() {
				crumb.Background(colors.hover)
			}
			crumb.Children(func() { ui.Text(c, label).SingleLine().Shrink(0).Role(ui.RoleNone) })
		}
	})
}

func (d *Desktop) pathMounts(menu *ui.Menu, pane *browser) {
	workspace, ok := d.workspaceByID(pane.workspaceID)
	if !ok {
		return
	}
	for _, root := range workspace.Roots {
		if menu.Item(root.Label()).ID(root.ID).Checked(root.ID == pane.place.RootID).Chosen() {
			d.navigate(pane, root.ID, ".")
		}
	}
}

func (d *Desktop) pathSuggestions(c *ui.Context, pane *browser) {
	p := &pane.pathNav
	if !p.editing || !d.pluginUI.settings.values.PathCompletion {
		return
	}
	colors := paletteColors(c)
	ui.Column(c.Key("path-suggestions")).FillWidth().Shrink(0).Padding(8).Gap(2).
		Background(colors.raised).Border(1, colors.divider).Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, filesLabel(c, "path.suggestions")).TextColor(colors.muted)
			ui.Spacer(c)
			ui.Text(c, "Tab · Enter · Esc").FontSize(12).TextColor(colors.muted)
		})
		for _, folder := range p.suggestions {
			d.iconRow(c.Key(folder.Path), folder.Path, "folder", false, false).
				FillWidth().Height(28).OnClick(func() {
				d.navigatePath(pane, pathRequest{rootID: folder.RootID, input: folder.Relative, historyIndex: -1})
			})
		}
	})
}

func (d *Desktop) pathError(c *ui.Context, pane *browser, width float32) {
	p := &pane.pathNav
	if p.diagnostic == "" {
		return
	}
	if width < 390 {
		ui.Column(c.Key("path-error")).FillWidth().Padding(6).Gap(6).Children(func() {
			d.pathErrorText(c, p)
			d.pathErrorActions(c, pane)
		})
		return
	}
	ui.Row(c.Key("path-error")).FillWidth().Padding(6).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			d.pathErrorText(c, p)
		})
		d.pathErrorActions(c, pane)
	})
}

func (d *Desktop) pathErrorText(c *ui.Context, state *pathNavigation) {
	ui.Text(c, filesLabel(c, "path.unavailable")+" "+state.failed.input).TextColor(c.Theme().Danger).Wrap()
	ui.Text(c, state.diagnostic).TextColor(c.Theme().TextMuted).Wrap()
}

func (d *Desktop) pathErrorActions(c *ui.Context, pane *browser) {
	p := &pane.pathNav
	ui.Button(c.Key("path-return"), filesLabel(c, "path.return")).OnClick(func() {
		p.clear()
		p.bar.Focus(c)
	})
	ui.Button(c.Key("path-retry"), filesLabel(c, "path.retry")).OnClick(func() { d.navigatePath(pane, p.failed) })
}
