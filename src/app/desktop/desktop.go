package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type Desktop struct {
	window             *mygo.Window
	store              *library.Workspaces
	settings           library.Settings
	stateDir           string
	context            context.Context
	cancel             context.CancelFunc
	sessions           map[string]*sessionOpen
	session            *library.Session
	status             string
	scanning           bool
	closing            bool
	closed             bool
	workspaceChange    chan struct{}
	retiringWorkspace  string
	workspaceMounts    workspaceMountState
	ignoreEditor       ignoreSettingsState
	cache              cacheSettingsState
	shellPage          string
	remote             remoteState
	terminal           terminalDock
	preview            previewState
	previewOpenRequest uint64
	documentResume     *documentResume
	providers          *plugins.Host
	runtime            *host.Runtime
	pluginUI           pluginState
	updates            desktopUpdateState
	palettes           paletteState
	git                gitState
	files              *library.Files
	operation          fileOperation
	fileImport         *fileImport
	fileClipboard      *fileClipboard
	clipboardRevision  uint64
	automation         automationState
	localMCP           *automation.Server
	tasks              taskState
	thumbnailViews     thumbnailViews
	sortRequests       chan sortUpdate
	sortDone           chan struct{}
	paneWrites         *paneLayoutWriter
	windowState        *windowStateStore
	windowStateKey     string

	filePanes     map[string]*filePaneGroup
	presentations map[string]library.WorkspacePresentation
	focused       *browser
	treeFrame     uint64
	treeChanges   treeChangeDispatcher
	shortcutFocus desktopShortcutFocus

	sidebarSize                 float32
	sidebarShare                float32
	sidebarWidth                float32
	sidebarCollapsed            bool
	sidebarPluginScroll         ui.ScrollState
	sidebarWorkspaceScroll      ui.ScrollState
	sidebarLastWorkspace        string
	sidebarRestoreSettingsFocus bool

	inspector    bool
	addOpen      bool
	addName      string
	addPath      string
	addRevision  uint64
	renameTarget string
	addError     string
	adding       bool
	removeOpen   bool
	removeTarget string
}

type sessionOpen struct {
	done        chan struct{}
	cancel      context.CancelFunc
	once        sync.Once
	value       *library.Session
	err         error
	lastUndo    library.UndoToken
	stopChanges func()
	published   atomic.Int64
	fileFilters fileFilterCache
}

func (s *sessionOpen) close() {
	s.cancel()
	<-s.done
	s.once.Do(func() {
		if s.stopChanges != nil {
			s.stopChanges()
		}
		if s.value != nil {
			_ = s.value.Close()
		}
	})
}

type browser struct {
	paneID             string
	workspaceID        string
	pendingWorkspace   string
	place              library.ViewState
	history            []library.ViewState
	historyPos         int
	search             string
	allRoots           bool
	kind               string
	collectionLabel    string
	collectionProvider string
	browsingDocuments  bool
	documentHistory    map[string]*documentHistoryView
	documentPages      map[string]documentPageState
	diagrams           map[string]*diagramBrowser
	artboardViewport   documents.CanvasViewport
	artboardTheme      artboardThemeMode
	artboardPicker     *artboardCanvasPicker
	selected           int
	rows               []library.Reference
	entries            map[int64]library.Entry
	filesDirty         bool
	metadata           fileMetadataPages
	tree               outlineState
	fileFilter         fileFilterState
	fileKeys           fileKeyboardState
	focusScope         ui.Handle
	toolbarState       explorerToolbarState
	inspectorRatio     float32
	inspectorInPlace   bool
	pathNav            pathNavigation
	browseTotals       library.BrowseTotals
	dropActive         bool
	dropDestination    string
	dropAction         library.Action
	order              ui.SortOrder
	visibleColumns     []ui.TableColumn
	list               ui.ListState
	grid               ui.GridState
	columns            fileColumnView
	emptyFiles         ui.Handle
	revision           uint64
	cancel             context.CancelFunc
}

func Open(stateDir string, bridge *documents.Bridge, compilers documents.Compilers, hidden, safeMode bool, ready func(error)) {
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		executable, err := os.Executable()
		var core *host.Runtime
		if err == nil {
			core, err = host.Open(ctx, stateDir, executable, compilers, safeMode)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				cancel()
				ready(err)
				return
			}
			ready(openDesktop(core, ctx, cancel, executable, bridge, hidden))
		})
	}()
}

func openDesktop(core *host.Runtime, ctx context.Context, cancel context.CancelFunc, executable string, bridge *documents.Bridge, hidden bool) error {
	stateDir := core.StateDir
	desktop := &Desktop{
		store: core.Store, stateDir: stateDir, settings: core.Store.Snapshot(), context: ctx, cancel: cancel,
		runtime: core, files: core.Files,
		sessions: make(map[string]*sessionOpen), filePanes: make(map[string]*filePaneGroup),
		sidebarShare: sidebarDefaultShare,
		preview:      previewState{bridge: bridge},
		providers:    core.Providers,
		pluginUI:     pluginState{packages: core.Providers.Packages(), startupOpen: core.Providers.StartupReport().HasNotice()},
	}
	server, err := startDesktopMCP(core, desktop)
	if err != nil {
		cancel()
		return errors.Join(err, core.Close())
	}
	desktop.localMCP = server
	desktop.presentations = desktop.settings.Presentations
	desktop.initializeSettings()
	desktop.initializePalettes()
	desktop.initializeRemote()
	desktop.windowState = &windowStateStore{path: filepath.Join(stateDir, "window-state.json")}
	desktop.windowStateKey = "main"
	var hasSavedSidebarWidth bool
	desktop.sidebarWidth, hasSavedSidebarWidth = desktop.windowState.sidebarWidth(desktop.windowStateKey)
	if !hasSavedSidebarWidth {
		desktop.sidebarWidth = max(0, desktop.presentations[desktop.settings.Active].SidebarWidth)
	}
	mygo.App.SetWindowStateStore(desktop.windowState)
	desktop.window = mygo.NewWindow(mygo.WindowOptions{
		Title: desktopApplicationName(), Width: 1420, Height: 920, UseContentSize: true, MinWidth: 800, MinHeight: 560,
		StateKey: desktop.windowStateKey, Content: ui.View(desktop.view), Hidden: hidden,
	})
	desktop.initializeUpdates(executable)
	core.DesktopSettings.OnChanged(func() { desktop.publishSettingsChange(desktop.reloadSettings) })
	desktop.reloadSettings()
	context.AfterFunc(ctx, mygo.Theme.OnUpdated(desktop.refreshActiveArtboardTheme))
	mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		if desktop.closed {
			return
		}
		event.PreventDefault()
		desktop.leavePaletteEditor(desktop.shutdown)
	})
	desktop.window.OnClose(func(event *mygo.CloseEvent) {
		if !desktop.closed {
			event.PreventDefault()
			if !desktop.closing && desktop.pluginUI.settings.values.WindowClose == "minimize" {
				desktop.window.Minimize()
				return
			}
			desktop.leavePaletteEditor(desktop.shutdown)
		}
	})
	desktop.startSortWriter()
	desktop.startPaneLayoutWriter()
	if !hasSavedSidebarWidth {
		desktop.paneWrites.queueSidebarWidth(desktop.sidebarWidth)
	}
	desktop.activate(desktop.settings.Active)
	return nil
}

func (d *Desktop) shutdown() {
	if d.closing {
		return
	}
	d.closing = true
	d.releaseHiddenThumbnails()
	d.status = "gasset.app.status.closing"
	d.stopDiagramWatch()
	d.cancelDocumentResume()
	d.terminal.stopAll()
	d.cancel()
	d.runtime.StopAdmission()
	d.preview.bridge.Clear()
	if d.preview.pngJob != nil {
		d.preview.pngJob.Cancel()
	}
	if job := d.preview.svgJob; job != nil {
		job.cancel()
	}
	workspaceChange := d.workspaceChange
	pluginChange := d.pluginUI.change
	settingsWrite := d.pluginUI.settings.writeDone
	updateDone := d.updates.done
	paletteWrite := d.palettes.writeDone
	fileSizes := d.pluginUI.settings.pendingSizes
	remoteWork := d.remote.done
	for _, connection := range d.remote.connections {
		connection.client.Close()
	}
	sessions := make([]*sessionOpen, 0, len(d.sessions))
	for _, session := range d.sessions {
		sessions = append(sessions, session)
	}
	d.window.Invalidate()
	go func() {
		d.terminal.work.Wait()
		<-d.sortDone
		<-d.paneWrites.done
		if workspaceChange != nil {
			<-workspaceChange
		}
		if pluginChange != nil {
			<-pluginChange
		}
		if settingsWrite != nil {
			<-settingsWrite
		}
		if updateDone != nil {
			<-updateDone
		}
		if paletteWrite != nil {
			<-paletteWrite
		}
		if fileSizes != nil {
			fileSizes.saveAtExit(d.runtime.DesktopSettings)
		}
		if remoteWork != nil {
			<-remoteWork
		}
		for _, session := range sessions {
			session.close()
		}
		_ = d.runtime.Close()
		mygo.RunOnMain(func() {
			d.closed = true
			if d.updates.restart {
				mygo.App.Relaunch()
			} else {
				mygo.App.Quit()
			}
		})
	}()
}

func (d *Desktop) browser() *browser {
	if d.focused != nil {
		return d.focused
	}
	group := d.filePanes[d.settings.Active]
	if group == nil {
		return nil
	}
	return group.first()
}

func (d *Desktop) refresh() {
	d.refreshPane(d.browser())
}

func (d *Desktop) refreshPanes() {
	for owner, group := range d.filePanes {
		for _, pane := range group.browsers {
			pane.filesDirty = true
			if owner == d.settings.Active {
				d.refreshPane(pane)
			}
		}
	}
}

func (d *Desktop) refreshSwitchedPane(pane *browser) {
	missingColumns := pane.browsesColumns() && slices.ContainsFunc(pane.columns.parents(), func(column *fileColumn) bool {
		return !column.loaded && column.err == nil
	})
	if directoryBrowserKind(pane.kind) || pane.filesDirty || pane.entries == nil ||
		len(pane.metadata.pending) != 0 || missingColumns {
		d.refreshPane(pane)
	}
}

func (d *Desktop) refreshPane(pane *browser) {
	d.loadFilePane(pane, true)
}

func (d *Desktop) loadFilePane(pane *browser, refreshColumns bool) {
	session := d.paneSession(pane)
	if session == nil {
		return
	}
	if directoryBrowserKind(pane.kind) {
		if pane.cancel != nil {
			pane.cancel()
			pane.cancel = nil
			pane.revision++
		}
		if pane.browsingDocuments {
			d.refreshDiagramBrowser(pane, session)
		} else {
			d.refreshDocumentHistory(pane, session)
		}
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	pane.filesDirty = true
	pane.tree.stop()
	open := d.sessions[pane.workspaceID]
	var startingRevision int64
	if open != nil {
		startingRevision = open.published.Load()
	}
	if pane.cancel != nil {
		pane.cancel()
	}
	ctx, cancel := context.WithCancel(session.Context)
	pane.cancel = cancel
	pane.revision++
	revision := pane.revision
	selection := pane.columns.selection
	query := library.Query{
		RootID: pane.place.RootID, Directory: pane.place.Directory, Search: pane.search,
		Sort:         d.settings.Sort,
		HideDotfiles: !d.pluginUI.settings.values.ShowHidden,
	}
	pane.order = ui.SortOrder{Column: string(d.settings.Sort.Field), Descending: d.settings.Sort.Descending}
	if pane.kind != "" {
		query.Types = []string{pane.kind}
		query.Provider = pane.collectionProvider
	} else {
		pane.fileFilter.apply(&query)
	}
	if pane.allRoots || pane.kind != "" {
		query.RootID = ""
	}
	query.KeepFolders = query.RootID != ""
	query.Hidden = query.RootID != "" && !query.HideDotfiles
	var parents []*fileColumn
	if pane.browsesColumns() {
		pane.columns.follow(pane.place)
		for _, column := range pane.columns.parents() {
			if refreshColumns || !column.loaded {
				parents = append(parents, column)
			}
		}
	}
	watchTree, rootKey := pane.watchesTree(), treeRoot(pane)
	go func() {
		defer end()
		defer cancel()
		if query.RootID != "" && query.HideDotfiles && query.Directory != "." && query.Directory != "" {
			if folder, moved := visibleAncestor(ctx, session, query.RootID, query.Directory); moved {
				d.window.Update(func() {
					if !d.closing && pane.revision == revision && d.paneSession(pane) == session {
						d.commitPath(pane, folder, pathRequest{historyIndex: -1})
					}
				})
				return
			}
		}
		var rows []library.Reference
		var entries []library.Entry
		var totals library.BrowseTotals
		var err error
		if query.RootID != "" {
			rows, entries, totals, err = session.BrowseReferences(ctx, query, metadataPage)
		} else {
			rows, err = session.Catalog.Ordered(ctx, query)
			if err == nil {
				entries, err = session.Catalog.Read(ctx, rows[:min(len(rows), metadataPage)])
			}
			if err == nil {
				for _, row := range rows {
					if row.Directory {
						totals.Folders++
					} else {
						totals.Files++
						totals.Bytes += row.Size
					}
				}
			}
		}
		if watchTree && errors.Is(err, os.ErrNotExist) {
			if folder := missingTreeAncestor(ctx, session, rootKey, query.Hidden); folder.RootID != "" {
				d.window.Update(func() {
					if !d.closing && pane.revision == revision && d.paneSession(pane) == session {
						d.commitPath(pane, folder, pathRequest{historyIndex: -1})
					}
				})
				return
			}
		}
		if err == nil && selection.id != 0 {
			index := slices.IndexFunc(rows, func(row library.Reference) bool { return row.ID == selection.id })
			if index >= 0 && !slices.ContainsFunc(entries, func(entry library.Entry) bool { return entry.ID == selection.id }) {
				if picked, readErr := session.Catalog.Read(ctx, rows[index:index+1]); readErr == nil {
					entries = append(entries, picked...)
				}
			}
		}
		d.window.Update(func() {
			if pane.revision != revision || d.paneSession(pane) != session || d.closing {
				return
			}
			if len(parents) == 0 {
				pane.cancel = nil
			}
			pane.columns.selection = fileColumnSelection{}
			if err != nil {
				pane.columns.loadErr = err
				if !errors.Is(err, context.Canceled) {
					d.report(err)
				}
				if open != nil && open.published.Load() > startingRevision && pane.treeNeedsBootstrap() && d.treeDisplayed(pane) {
					d.refreshPane(pane)
				}
				return
			}
			pane.filesDirty = false
			pane.columns.loadErr = nil
			pane.browseTotals = totals
			var previous int64
			if pane.selected >= 0 && pane.selected < len(pane.rows) {
				previous = pane.rows[pane.selected].ID
			}
			if selection.id != 0 {
				previous = selection.id
			}
			pane.rows = rows
			pane.entries = make(map[int64]library.Entry, len(entries))
			pane.metadata.reset([]int{0})
			pane.tree.reset(treeRoot(pane), rows, entries)
			pane.tree.generation = session.Generation
			pane.tree.ctx, pane.tree.cancel = context.WithCancel(session.Context)
			if open != nil {
				if latest := open.published.Load(); latest > startingRevision {
					branch := pane.tree.branch(pane.tree.root)
					branch.dirty, branch.revision = latest, latest
				}
			}
			for _, entry := range entries {
				pane.entries[entry.ID] = entry
			}
			pane.selected = slices.IndexFunc(rows, func(item library.Reference) bool { return item.ID == previous })
			if pane.place.Mode != "Tree" {
				pane.pruneFileSelection()
			}
			if selection.id != 0 && pane.browsesColumns() && pane.selected >= 0 {
				list := &pane.columns.active().list
				list.Choose(pane.selected)
				list.ScrollIntoView(pane.selected)
				if selection.submit && d.browser() == pane {
					if entry, ok := selectedEntry(pane); ok {
						d.submitFileEntry(pane, entry)
					}
				}
			}
		})
		d.loadColumnParents(ctx, session, pane, revision, query, parents)
		if len(parents) > 0 {
			d.window.Update(func() {
				if pane.revision == revision && d.paneSession(pane) == session && !d.closing {
					pane.cancel = nil
				}
			})
		}
	}()
}

func (d *Desktop) report(err error) {
	d.status = ""
	if err != nil {
		d.status = err.Error()
	}
}

func (d *Desktop) view(c *ui.Context) {
	d.treeFrame++
	defer d.releaseHiddenThumbnails()
	*shortcutFrame(c) = d.pluginUI.settings.values.Shortcuts
	c.SetMenuPresentation(ui.PopoverMenus)
	resolved := d.palette(c.Theme().Dark)
	colors := nativePalette(resolved)
	*paletteFrame(c) = colors
	theme := applyPalette(c.Theme(), colors)
	theme.FontSize = float32(d.pluginUI.settings.values.FontSize)
	c.SetTheme(&theme)
	workspacePreview := d.preview.full && (d.preview.renderer == "mermaid" || d.preview.renderer == "uipreview")
	switch {
	case d.pluginUI.show:
		d.pluginSettings(c)
	case d.preview.full && !workspacePreview && !d.terminal.visible:
		d.documentViewer(c)
	default:
		width, height := c.Size()
		d.workspaceShell(c, &theme, width, height)
	}
	d.bindDesktopShortcuts(c)
	d.addDialog(c)
	d.gitRegistrationDialog(c)
	d.pngDialog(c)
	d.installDialog(c)
	d.pluginStartupDialog(c)
	d.operationDialog(c)
	d.fileImportDialog(c)
	d.taskCenter(c)
	if d.removeOpen {
		if choice := ui.AlertDialog(c, &d.removeOpen, appLabel(c, "workspace.remove"),
			appLabel(c, "workspace.remove.confirmation"), appLabel(c, "cancel"), appLabel(c, "workspace.remove")); choice == 1 {
			d.removeWorkspace(d.removeTarget)
		}
	}
}

func (d *Desktop) workspacePage(c *ui.Context, theme *ui.Theme, width, height float32) {
	status := d.status != "" || d.preview.pngJob != nil || d.git.show && d.scanning || !d.git.show && d.browser() == nil
	if status {
		height = max(0, height-28)
	}
	ui.Themed(c, theme).Background(ui.Transparent).Fill().Children(func() {
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
			switch {
			case d.preview.full && d.preview.renderer == "uipreview":
				d.artboardViewer(c, width)
			case d.preview.full && d.preview.renderer == "mermaid":
				d.diagramViewer(c, width)
			case d.preview.full:
				d.documentViewer(c)
			case d.remote.active != "" && d.git.show:
				d.gitPage(c, width, height)
			case d.remote.active != "" && d.remote.views[d.remote.active].feature != workspaceOverviewPage && d.featureAvailable("files"):
				d.remoteFiles(c, width)
			case d.remote.active != "":
				d.remoteWorkspaceOverview(c)
			default:
				d.workspaceContent(c, width, height)
				d.remoteStatus(c)
			}
		})
		if status {
			d.statusBar(c)
		}
	})
}

func (d *Desktop) statusBar(c *ui.Context) {
	ui.Row(c.Key("file-status")).FillWidth().Height(28).Padding(0, 8).Gap(8).AlignItems(ui.Center).
		Background(paletteColors(c).raised).Children(func() {
		if d.scanning {
			ui.Text(c, appLabel(c, "task.kind.resource.scan")).TextColor(c.Theme().TextMuted)
		}
		if d.status != "" {
			ui.Text(c, surfaceLabel(c.Locale(), d.status)).SingleLine().Grow(1)
		} else if pane := d.browser(); pane != nil {
			ui.Textf(c, appLabel(c, "status.items"), len(pane.rows)).Grow(1)
		}
		if d.preview.pngJob != nil {
			ui.Textf(c, appLabel(c, "status.export"), d.preview.exportProgress)
			ui.Button(c, appLabel(c, "status.export.cancel")).OnClick(d.preview.pngJob.Cancel)
		}
	})
}

func (d *Desktop) selectWorkspace(id string) {
	if d.closing || d.workspaceChange != nil {
		return
	}
	if id == d.settings.Active {
		if d.remote.active != "" {
			d.leaveRemote()
			d.resumeDocumentPage(d.browser())
		}
		return
	}
	done := make(chan struct{})
	d.workspaceChange = done
	go func() {
		defer close(done)
		err := d.store.Select(id)
		settings := d.store.Snapshot()
		d.window.Update(func() {
			d.workspaceChange = nil
			d.report(err)
			if err == nil && !d.closing {
				d.suspendDocumentPage()
				d.leaveRemote()
				d.settings = settings
				d.activate(id)
			}
		})
	}()
}

func (d *Desktop) beginAdd() {
	if d.closing || d.workspaceChange != nil {
		return
	}
	d.addRevision++
	d.addName, d.addPath, d.addError, d.addOpen = "", "", "", true
	d.renameTarget = ""
}

func (d *Desktop) beginRename(workspace library.Workspace) {
	if d.closing || d.workspaceChange != nil {
		return
	}
	d.addRevision++
	d.renameTarget = workspace.ID
	d.addName, d.addPath, d.addError, d.addOpen = workspace.Name, "", "", true
}

func (d *Desktop) addDialog(c *ui.Context) {
	ui.DialogBase(c.Key("workspace-add"), &d.addOpen, func(backdrop, panel ui.Element) {
		theme := c.Theme()
		colors := paletteColors(c)
		width, height := c.Size()
		editing := d.renameTarget != ""
		darkAdd := theme.Dark && !editing
		backdrop.Background(ui.RGBA(0, 0, 0, 0.4))
		panel.Width(510).MaxWidth(max(0, width-theme.Space(10))).MaxHeight(max(0, height-theme.Space(10))).
			Padding(theme.Space(5)).Radius(theme.Space(2.5)).Background(theme.Background).
			Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.3))
		if darkAdd {
			backdrop.Background(ui.RGBA(0, 0, 0, 0.52))
			panel.Background(colors.raised.Mix(colors.text, 0.05)).Border(1, colors.border.Mix(colors.raised, 0.35)).
				Shadow(0, 12, 28, 0, ui.RGBA(0, 0, 0, 0.45))
		}
		ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
			title := "workspace.add"
			if editing {
				title = "workspace.rename"
			}
			ui.Text(c, appLabel(c, title)).FontSize(15).Bold()
			ui.Row(c).FillWidth().Height(30).Gap(8).AlignItems(ui.Center).Children(func() {
				label := appLabel(c, "workspace.name")
				ui.Text(c, label).Width(58).TextColor(c.Theme().TextMuted)
				ui.TextInput(c.Key("workspace-name"), &d.addName).Label(label).MinWidth(0).Grow(1)
			})
			if !editing {
				ui.Row(c).FillWidth().Height(30).Gap(8).AlignItems(ui.Center).Children(func() {
					label := appLabel(c, "workspace.path")
					ui.Text(c, label).Width(58).TextColor(c.Theme().TextMuted)
					ui.TextInput(c.Key("workspace-path"), &d.addPath).Label(label).MinWidth(0).Grow(1)
					d.iconRow(c.Key("workspace-browse"), "", "folder", false, false).Width(30).Height(30).
						Label(appLabel(c, "workspace.browse")).Tooltip(appLabel(c, "workspace.browse")).OnClick(d.chooseFolders)
				})
				drop := ui.Column(c.Key("workspace-dialog-drop")).FillWidth().Height(78).
					Padding(12).Gap(6).Border(1, c.Theme().Border).Radius(4)
				if darkAdd {
					drop.Background(colors.surface)
				}
				if dropped := drop.DroppedFiles(); len(dropped) > 0 && !d.adding {
					d.addFolders(dropped)
				}
				drop.Children(func() {
					ui.Text(c, appLabel(c, "workspace.drop_title"))
					ui.Text(c, appLabel(c, "workspace.drop_detail")).FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
				})
			}
			if d.addError != "" {
				ui.Text(c, d.addError).FontSize(12).TextColor(c.Theme().Danger).Wrap()
			}
			ui.Box(c).FillWidth().Height(1).Background(paletteColors(c).divider)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spacer(c)
				ui.Button(c, appLabel(c, "cancel")).Disabled(d.adding).OnClick(func() { d.addOpen = false })
				ui.PrimaryButton(c, appLabel(c, "workspace.save")).Disabled(d.adding || strings.TrimSpace(d.addName) == "" || !editing && strings.TrimSpace(d.addPath) == "").
					OnClick(d.saveWorkspace)
			})
		})
	})
}

func (d *Desktop) chooseFolders() {
	revision := d.addRevision
	title := surfaceLabel(mygo.App.Locale(), "gasset.app.workspace.browse")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: d.window, Title: title, Directory: true,
		})
		d.window.Update(func() {
			if !d.addOpen || d.adding || revision != d.addRevision {
				return
			}
			if err != nil {
				d.addError = err.Error()
			} else {
				d.addFolders(paths)
			}
		})
	}()
}

func (d *Desktop) addFolders(paths []string) {
	if len(paths) == 0 {
		return
	}
	d.addPath, d.addError = paths[0], ""
	if d.addName == "" {
		d.addName = filepath.Base(d.addPath)
	}
}

func (d *Desktop) saveWorkspace() {
	if d.closing || d.workspaceChange != nil {
		return
	}
	id, name, directory := d.renameTarget, d.addName, strings.TrimSpace(d.addPath)
	d.adding = true
	done := make(chan struct{})
	d.workspaceChange = done
	go func() {
		defer close(done)
		var workspace library.Workspace
		var err error
		if id == "" {
			workspace, err = d.store.Add(name, []string{directory})
		} else {
			err = d.store.Rename(id, name)
		}
		settings := d.store.Snapshot()
		d.window.Update(func() {
			d.adding = false
			d.workspaceChange = nil
			if d.closing {
				return
			}
			if err != nil {
				d.addError = err.Error()
				return
			}
			if id == "" {
				d.suspendDocumentPage()
				d.leaveRemote()
			}
			d.settings = settings
			d.addOpen = false
			if id == "" {
				d.workspaceMounts.clearStatus()
				d.activate(workspace.ID)
			}
		})
	}()
}

func (d *Desktop) closeWorkspace(id string) {
	if d.sessions[id] != nil {
		d.retireWorkspace(id, false)
	}
}

func (d *Desktop) removeWorkspace(id string) {
	d.retireWorkspace(id, true)
}

func (d *Desktop) retireWorkspace(id string, remove bool) {
	if id == "" || d.closing || d.workspaceChange != nil {
		return
	}
	open, client := d.sessions[id], d.automation.clients[id]
	wasActive := id == d.settings.Active
	d.retiringWorkspace = id
	d.workspaceMounts.clearStatus()
	d.status = "gasset.app.workspace.close"
	if remove {
		d.status = "gasset.app.workspace.removing"
	}
	done := make(chan struct{})
	d.workspaceChange = done
	go func() {
		defer close(done)
		var err error
		d.flushPaneLayouts()
		if remove {
			err = d.store.Remove(id)
		} else {
			err = d.store.Deactivate(id)
		}
		retired := err == nil
		if retired {
			if client != nil {
				err = errors.Join(err, client.Close())
			}
			if open != nil {
				open.cancel()
				<-open.done
				if open.stopChanges != nil {
					open.stopChanges()
				}
			}
			err = errors.Join(err, d.runtime.CloseWorkspace(id))
		}
		settings := d.store.Snapshot()
		d.window.Update(func() {
			d.workspaceChange, d.retiringWorkspace = nil, ""
			if retired {
				delete(d.sessions, id)
				delete(d.automation.clients, id)
			}
			if d.closing {
				return
			}
			d.settings = settings
			d.status = ""
			if retired {
				d.detachWorkspacePanes(id)
				if remove {
					delete(d.presentations, id)
				}
				if wasActive {
					d.activate(settings.Active)
				}
			} else if open != nil {
				d.showSession(id, open)
			}
			if err != nil {
				d.report(err)
			}
		})
	}()
}

func selectedEntry(pane *browser) (library.Entry, bool) {
	if pane.place.Mode == "Tree" {
		return pane.tree.selectedEntry()
	}
	if pane.selected < 0 || pane.selected >= len(pane.rows) {
		return library.Entry{}, false
	}
	entry, found := pane.entries[pane.rows[pane.selected].ID]
	return entry, found
}

func sourcePath(root library.Root, entry library.Entry) (string, error) {
	path, err := root.Resolve(entry.Relative)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !entry.Directory && (entry.Modified != info.ModTime().UnixNano() || entry.Size != info.Size()) {
		return "", errors.New("file changed; refresh the library")
	}
	return path, nil
}

func (d *Desktop) openEntry(pane *browser, entry library.Entry) {
	root, ok := d.paneRoot(pane, entry.RootID)
	if !ok {
		return
	}
	if entry.Directory {
		d.navigate(pane, root.ID, entry.Relative)
		return
	}
	if d.canPreview(entry) {
		d.openPreview(pane, entry, false)
		return
	}
	d.openEntryInSystem(root, entry)
}

func (d *Desktop) submitFileEntry(pane *browser, entry library.Entry) {
	root, ok := d.paneRoot(pane, entry.RootID)
	if !ok {
		return
	}
	switch {
	case entry.Directory:
		d.navigate(pane, root.ID, entry.Relative)
	case isHistoryDocument(entry) && d.canPreview(entry):
		d.openPreview(pane, entry, false)
	case d.pluginUI.settings.values.FileOpen == preferences.OpenInFileInformation:
		d.openFileDetails(pane)
	default:
		d.openEntryInSystem(root, entry)
	}
}

func (d *Desktop) openEntryInSystem(root library.Root, entry library.Entry) {
	go func() {
		var path string
		var err error
		if entry.Symlink {
			path, err = root.ResolveBrowseLink(entry, true)
		} else {
			path, err = sourcePath(root, entry)
		}
		if err == nil {
			err = mygo.Shell.OpenPath(path)
		}
		d.window.Update(func() { d.report(err) })
	}()
}

func byteSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size) / 1024
	for index, unit := range units {
		if value < 1024 || index == len(units)-1 {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return ""
}

func modified(entry library.Entry) string {
	if entry.Modified == 0 {
		return "—"
	}
	return time.Unix(0, entry.Modified).UTC().Format("2006-01-02 15:04")
}
