package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type previewState struct {
	owner                sdk.OwnerRef
	bridge               *documents.Bridge
	web                  *mygo.WebView
	entry                library.Entry
	pane                 *browser
	session              *library.Session
	revision             string
	neighbors            *previewFileTargets
	body                 string
	screens              []documents.Screen
	screen               string
	renderer             string
	quick                bool
	full                 bool
	loading              bool
	reloading            bool
	reloadPending        bool
	source               bool
	ready                bool
	returnTo             documentReturn
	historyOpenRevision  string
	initialViewport      documents.ViewportPosition
	diagramPosition      documents.ViewportPosition
	diagnostic           string
	pngOpen              bool
	choosingOutput       bool
	preparingPNG         bool
	pngWidth, pngHeight  string
	ratio                float64
	pngJob               *documents.PNGJob
	pngOwner             sdk.OwnerRef
	svgJob               *previewSVGJob
	exportWeb            *mygo.WebView
	exportProgress       int
	diagramScale         float64
	diagramFitScale      float64
	diagramViewportWait  map[string]func(documents.DiagramInput, error)
	diagramRenderedBody  string
	diagramWatch         *diagramSourceWatch
	markdown             *markdownDiagramView
	markdownRequest      *markdownDiagramView
	artboardRevision     string
	artboardProblem      *artboard.SourceProblem
	artboardReady        func(error)
	artboardViewportWait map[string]func(documents.CanvasInput, error)
	artboardLastValid    string
	artboardPalette      *documents.PaletteIdentity
	artboardDirect       bool
	artboardOrigin       *diagramOrigin
}

func (d *Desktop) canPreview(entry library.Entry) bool {
	if d.providers == nil || entry.ID <= 0 || entry.Directory {
		return false
	}
	kind, _, ok := d.providers.ResourceType(entry.Type.Provider, entry.Type.ID)
	return ok && kind.Renderer != ""
}

func (d *Desktop) openPreview(pane *browser, entry library.Entry, quick bool) {
	d.openPreviewScreen(pane, entry, quick, "")
}

func (d *Desktop) openPreviewScreen(pane *browser, entry library.Entry, quick bool, screen string) {
	if session := d.paneSession(pane); session != nil {
		d.loadPreviewScreen(session.Context, pane, entry, quick, screen, false, nil, nil)
	}
}

func (d *Desktop) loadPreviewScreen(ctx context.Context, pane *browser, entry library.Entry, quick bool, screen string,
	directArtboard bool, origin *diagramOrigin, complete func(error)) {
	d.loadPreviewWithState(ctx, pane, entry, quick, screen, directArtboard, origin, nil, complete)
}

func (d *Desktop) loadPreviewWithState(ctx context.Context, pane *browser, entry library.Entry, quick bool, screen string,
	directArtboard bool, origin *diagramOrigin, remembered *rememberedDocument, complete func(error)) {
	var err error
	defer func() {
		if err != nil && complete != nil {
			complete(err)
		}
	}()
	root, ok := d.paneRoot(pane, entry.RootID)
	session := d.paneSession(pane)
	if !ok || session == nil {
		err = errors.New("the viewer source is outside the active workspace")
		return
	}
	kind, owner, available := d.providers.ResourceType(entry.Type.Provider, entry.Type.ID)
	if !available {
		err = errors.New("the viewer provider is unavailable")
		return
	}
	end, beginErr := session.BeginWork()
	if beginErr != nil {
		err = beginErr
		return
	}
	d.preview.markdown, d.preview.markdownRequest = nil, nil
	page := d.beginPreview(pane, session, entry, sdk.OwnerRef{
		ProviderID: owner.ID, Generation: owner.Generation, Scope: session.Scope(),
	}, kind.Renderer, quick, screen)
	if page == nil {
		end()
		err = errors.New(d.preview.diagnostic)
		return
	}
	if remembered != nil {
		d.applyRememberedDocument(remembered)
	}
	if kind.Renderer == "uipreview" {
		d.preview.artboardReady = complete
		d.preview.artboardDirect = directArtboard
		d.preview.artboardOrigin = origin
		if directArtboard {
			d.refreshArtboardCanvasPicker()
		}
	}
	revision := d.preview.revision
	options := documents.CompileOptions{Screen: screen}
	if kind.Renderer == "uipreview" {
		options.Palette = d.palette(pane.artboardTheme.effectiveDark())
		options.AllScreens = !quick
		if remembered != nil {
			options.Screen = ""
		}
	}
	go func() {
		defer end()
		readCtx, cancelRead := context.WithCancel(ctx)
		defer cancelRead()
		stop := context.AfterFunc(session.Context, cancelRead)
		defer stop()
		var source documents.Source
		var body []byte
		var fileRevision string
		path, err := sourcePath(root, entry)
		if err == nil && kind.Renderer == "uipreview" {
			snapshot, problem := root.ReadSourceSnapshot(readCtx, entry.Relative, artboard.SourceLimit)
			body, fileRevision, err = snapshot.Body, snapshot.Revision, problem
			if err == nil {
				validation := artboard.Validate(session.Workspace, root.ID, string(body))
				if !validation.Valid {
					issue := validation.Diagnostics[0]
					err = artboard.Diagnostic{Line: issue.Line, Column: issue.Column, Message: issue.Message}
				}
			}
		}
		if err == nil {
			var info sdk.Inspection
			provider, enabled := d.providers.Find(entry.Type.Provider)
			if !enabled {
				err = errors.New("the viewer provider is unavailable")
			} else {
				ctx, cancel := context.WithTimeout(readCtx, 5*time.Second)
				action := "inspect"
				if selected, ok := d.providers.CapabilityAction(provider.ID, entry.Type.ID, "preview"); ok {
					action = selected
				}
				err = d.providers.Call(ctx, session.Scope(), provider.ID, action,
					sdk.FileRequest{Path: path, Root: root.Path}, &info)
				cancel()
			}
		}
		if err == nil {
			if kind.Renderer != "uipreview" {
				body, err = documents.ReadSource(readCtx, root, entry)
			}
			if err == nil {
				source, _, err = d.runtime.Documents.Prepare(readCtx, kind.Renderer, body, session.Workspace, root, options)
			}
		}
		d.window.Update(func() {
			if d.preview.revision != revision || d.paneSession(pane) != session || d.closing {
				return
			}
			if current, ok := d.providers.Find(owner.ID); !ok || current.Generation != owner.Generation {
				d.closePreview()
				return
			}
			if ctx.Err() != nil {
				d.closePreview()
				return
			}
			d.preview.body = string(body)
			d.preview.artboardRevision = fileRevision
			if err != nil {
				d.preview.loading = false
				d.preview.diagnostic = err.Error()
				if kind.Renderer == "uipreview" {
					d.finishArtboardPreview(err)
				}
				return
			}
			d.preview.screens = source.Screens
			if kind.Renderer == "uipreview" {
				d.preview.artboardLastValid, d.preview.artboardPalette = string(body), source.Palette
				if remembered != nil && d.preview.screen != "" && !slices.ContainsFunc(source.Screens, func(candidate documents.Screen) bool {
					return candidate.ID == d.preview.screen
				}) {
					d.preview.screen = ""
					d.preview.initialViewport = documents.ViewportPosition{}
				}
			}
			if len(source.Screens) > 0 && d.preview.screen == "" && (kind.Renderer != "uipreview" || quick) {
				d.preview.screen = source.Screens[0].ID
			}
			d.presentPreview(page, source, revision)
		})
	}()
}

func (d *Desktop) beginPreview(pane *browser, session *library.Session, entry library.Entry,
	owner sdk.OwnerRef, renderer string, quick bool, screen string) *mygo.Page {
	d.preview.cancelFileTargets()
	d.previewOpenRequest++
	d.cancelDocumentResume()
	d.stopDiagramWatch()
	d.cancelDiagramViewport()
	d.cancelArtboardViewport()
	d.finishArtboardPreview(context.Canceled)
	d.preview.artboardRevision, d.preview.artboardProblem = "", nil
	d.preview.artboardLastValid, d.preview.artboardPalette = "", nil
	d.preview.artboardDirect = false
	d.preview.artboardOrigin = nil
	d.preview.revision = rand.Text()
	d.preview.owner = owner
	d.preview.entry, d.preview.quick, d.preview.full = entry, quick, !quick
	d.preview.pane, d.preview.session = pane, session
	d.preview.returnTo, d.preview.historyOpenRevision = 0, d.preview.revision
	if pane.kind == "" {
		d.preview.returnTo = returnToFiles
	} else if directoryBrowserKind(pane.kind) && !pane.browsingDocuments {
		d.preview.returnTo = returnToHistory
	}
	d.preview.renderer = renderer
	d.preview.screen = screen
	if screen == "" {
		d.preview.screens = nil
	}
	d.preview.loading, d.preview.ready, d.preview.source = true, false, false
	d.preview.diagramScale, d.preview.diagramFitScale = 1, 1
	d.preview.initialViewport, d.preview.diagramPosition = documents.ViewportPosition{}, documents.ViewportPosition{}
	d.preview.diagramRenderedBody = ""
	d.preview.reloading, d.preview.reloadPending = false, false
	d.preview.body, d.preview.diagnostic = "", ""
	d.preview.bridge.Clear()
	if d.preview.web == nil {
		view, err := d.window.NewWebView(mygo.WebViewOptions{
			URL: "/", Page: mygo.PageOptions{BackgroundThrottling: mygo.ThrottlingOff},
		})
		if err != nil {
			d.preview.loading = false
			d.preview.diagnostic = err.Error()
			return nil
		}
		d.preview.web = view
	}
	if renderer == "mermaid" {
		d.watchDiagramSource(session, entry)
	}
	return d.preview.web.Page()
}

func (d *Desktop) presentPreview(page *mygo.Page, source documents.Source, revision string) {
	d.cancelDiagramViewport()
	d.cancelArtboardViewport()
	source.Revision = revision
	source.Shortcuts = d.previewWebShortcuts()
	if d.preview.initialViewport.Scale > 0 {
		position := d.preview.initialViewport
		source.InitialViewport = &position
	}
	source.Artboard = d.preview.renderer == "uipreview" && d.preview.full
	if source.Artboard {
		source.ArtboardScreenID = d.preview.screen
		style := d.currentArtboardChrome()
		source.ArtboardStyle = &style
	}
	if view := d.preview.markdown; d.preview.renderer == "mermaid" && view != nil &&
		view.index >= 0 && view.index < len(view.document.Blocks) {
		source.DiagramStartLine = view.document.Blocks[view.index].Line
	}
	if d.preview.full && d.preview.renderer == "mermaid" {
		color := d.colors(mygo.Theme.IsDark()).sidebar
		source.DiagramCanvasColor = previewColor(color)
		source.DiagramKind = d.preview.diagramKind()
	}
	d.preview.bridge.Show(page, source, func(diagnostic string) {
		d.window.Update(func() {
			if d.preview.revision == revision && !d.closing {
				wasReady := d.preview.ready
				_, d.preview.ready = d.preview.bridge.Snapshot()
				if d.preview.ready {
					d.preview.initialViewport = documents.ViewportPosition{}
				}
				d.preview.loading = false
				d.preview.diagnostic = diagnostic
				if d.preview.renderer == "mermaid" && diagnostic == "" && d.preview.ready {
					d.preview.diagramRenderedBody = source.Body
				}
				d.recordDocumentOpen()
				if d.preview.ready && !wasReady && d.preview.full && !d.pluginUI.show &&
					(d.preview.renderer == "mermaid" || source.Artboard) {
					d.preview.web.Focus()
				}
				if d.preview.renderer == "mermaid" {
					var err error
					if diagnostic != "" {
						err = errors.New(diagnostic)
					}
					d.finishDiagramRefresh(err)
				}
				if d.preview.renderer == "uipreview" {
					var err error
					if diagnostic != "" {
						err = errors.New(diagnostic)
					}
					d.finishArtboardPreview(err)
				}
				d.finishPendingPreviewReload()
			}
		})
	}, d.handleDiagramInput, d.handleArtboardViewportInput)
}

func (d *Desktop) closePreview() {
	d.preview.cancelFileTargets()
	d.previewOpenRequest++
	d.cancelDocumentResume()
	if pane := d.browser(); pane != nil {
		if view := pane.documentHistory[pane.kind]; view != nil {
			view.open++
		}
	}
	d.stopDiagramWatch()
	d.cancelDiagramViewport()
	d.cancelArtboardViewport()
	if d.preview.full && d.preview.renderer == "uipreview" && d.preview.pane != nil && d.preview.ready {
		d.preview.pane.artboardViewport = d.preview.bridge.CanvasViewport(d.preview.revision)
	}
	d.finishArtboardPreview(context.Canceled)
	d.preview.artboardLastValid, d.preview.artboardPalette = "", nil
	d.preview.artboardDirect = false
	d.preview.artboardOrigin = nil
	d.preview.revision = ""
	d.preview.markdown, d.preview.markdownRequest = nil, nil
	d.preview.pane, d.preview.session = nil, nil
	d.preview.quick, d.preview.full = false, false
	d.preview.returnTo, d.preview.historyOpenRevision = 0, ""
	d.preview.reloadPending = false
	d.preview.pngOpen = false
	d.preview.bridge.Clear()
}

func (d *Desktop) quickLook(c *ui.Context) {
	if !d.preview.quick {
		return
	}
	if ui.Modal(c.Key("quick-look"), &d.preview.quick, func() {
		d.bindViewerShortcuts(c, true)
		ui.Column(c).Width(920).Height(590).MaxWidth(920).Padding(12).Gap(8).Children(func() {
			ui.Toolbar(c, func() {
				ui.Text(c, d.preview.entry.Name).SingleLine().Bold().Grow(1)
				d.previewStepButtons(c)
				ui.PrimaryButton(c, appLabel(c, "shortcut.open_viewer")).OnClick(func() {
					d.openPreview(d.preview.pane, d.preview.entry, false)
				})
				closeLabel := appLabel(c, "modal.close")
				shortcutTooltip(c, ui.Button(c, closeLabel), closeLabel, "return_to_files").OnClick(d.returnFromPreview)
			}).Label("Quick Look")
			d.documentBody(c)
		})
	}).Dismissed() {
		d.returnFromPreview()
	}
}

func (d *Desktop) previewStepButtons(c *ui.Context) {
	for index, id := range []string{"previous_item", "next_item"} {
		direction := 2*index - 1
		label := appLabel(c, "shortcut."+id)
		shortcutTooltip(c, ui.Button(c.Key(id), label), label, id).
			Disabled(!d.preview.canStepFile(direction)).OnClick(func() { d.runViewerShortcut(id) })
	}
}

func (d *Desktop) stepPreview(delta int) {
	pane := d.preview.pane
	session := d.preview.session
	if pane == nil || session == nil || d.preview.loading || d.paneSession(pane) != session {
		return
	}
	if d.preview.renderer == "uipreview" && d.preview.full && !d.preview.followsFileOrder() {
		d.navigateArtboardTarget(session.Context, delta, func(_ bool, err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				d.report(err)
			}
		})
		return
	}
	if d.preview.canStepFile(delta) {
		entry := d.preview.neighbors.entries[(delta+1)/2]
		if pane.revealPreviewFile(entry) {
			d.openPreview(pane, entry, d.preview.quick)
		}
	}
}

func (pane *browser) previewableFileOrder() []int64 {
	rows := make([]int64, 0, pane.fileRowCount())
	if pane.place.Mode == "Tree" {
		for index := range pane.tree.outline.Rows() {
			if entry, ok := pane.tree.actionEntry(pane.tree.itemAt(index)); ok && entry.ID > 0 && !entry.Directory {
				rows = append(rows, entry.ID)
			}
		}
	} else {
		for _, row := range pane.rows {
			if row.ID > 0 && !row.Directory {
				rows = append(rows, row.ID)
			}
		}
	}
	return rows
}

func (pane *browser) revealPreviewFile(entry library.Entry) bool {
	if pane.place.Mode == "Tree" {
		for index := range pane.tree.outline.Rows() {
			item := pane.tree.itemAt(index)
			if source, ok := pane.tree.actionEntry(item); ok && source.ID == entry.ID {
				pane.selectFileRow(index, 0)
				pane.tree.outline.List.Choose(index)
				pane.tree.outline.List.ScrollIntoView(index)
				return true
			}
		}
		return false
	}
	index := slices.IndexFunc(pane.rows, func(row library.Reference) bool { return row.ID == entry.ID })
	if index < 0 {
		return false
	}
	pane.selectFileRow(index, 0)
	pane.selected = index
	pane.entries[entry.ID] = entry
	switch pane.place.Mode {
	case "Grid":
		pane.grid.ScrollIntoView(index)
	case fileColumnsMode:
		if column := pane.columns.active(); column != nil {
			column.list.Choose(index)
			column.list.ScrollIntoView(index)
		}
	default:
		pane.list.Choose(index)
		pane.list.ScrollIntoView(index)
	}
	return true
}

func (d *Desktop) documentViewer(c *ui.Context) {
	d.bindViewerShortcuts(c, false)
	ui.Column(c.Key("document-viewer")).Fill().Children(func() {
		ui.Toolbar(c, func() {
			back := d.documentBackLabel(c, filesLabel(c, "path.back"))
			shortcutTooltip(c, ui.Button(c, back), back, "return_to_files").OnClick(d.returnFromPreview)
			d.previewStepButtons(c)
			ui.Text(c, d.preview.entry.Name).Bold().SingleLine().Grow(1)
			for _, id := range []string{"fit", "actual_size", "find_in_preview"} {
				label := appLabel(c, "shortcut."+id)
				shortcutTooltip(c, ui.Button(c.Key(id), label), label, id).
					Disabled(!d.preview.ready).OnClick(func() { d.runViewerShortcut(id) })
			}
			ui.Button(c, "Source Text").Disabled(d.preview.entry.Type.ID == "image" || d.preview.entry.Type.ID == "image.ico").OnClick(func() {
				d.preview.source = !d.preview.source
			})
			viewerExportMenu(c.Key("document-export"), !d.preview.ready || d.previewExportBusy(), d.beginPNG, d.exportSVG)
		}).Label("Document Viewer")
		d.documentBody(c)
	})
}

func viewerExportMenu(c *ui.Context, disabled bool, exportPNG, exportSVG func()) {
	label := surfaceLabel(c.Locale(), "gasset.framework.viewer.export")
	ui.MenuButton(c, label, func(menu *ui.Menu) {
		if menu.Item("PNG").ID("png").Disabled(disabled).Chosen() {
			exportPNG()
		}
		if exportSVG != nil && menu.Item("SVG").ID("svg").Disabled(disabled).Chosen() {
			exportSVG()
		}
	}).Height(28).Shrink(0).Label(label).Tooltip(label).Disabled(disabled)
}

func (d *Desktop) beginPNG() {
	scene, ready := d.preview.bridge.Snapshot()
	if !ready {
		return
	}
	size := math.Min(1, documents.MaxSide/math.Max(scene.Width, scene.Height))
	d.preview.pngWidth = strconv.Itoa(max(1, int(math.Round(scene.Width*size))))
	d.preview.pngHeight = strconv.Itoa(max(1, int(math.Round(scene.Height*size))))
	d.preview.ratio = scene.Width / scene.Height
	d.preview.pngOpen = true
}

func (d *Desktop) pngDialog(c *ui.Context) {
	ui.Modal(c.Key("export-options"), &d.preview.pngOpen, func() {
		ui.Column(c).Width(420).Padding(20).Gap(12).Children(func() {
			ui.Text(c, "Export PNG").Bold().FontSize(20)
			ui.Text(c, d.preview.entry.Name).SingleLine().TextColor(c.Theme().TextMuted)
			ui.Row(c).Gap(12).Children(func() {
				ui.Column(c).Grow(1).Gap(3).Children(func() {
					ui.Text(c, "Width (px)")
					ui.TextInput(c.Key("png-width"), &d.preview.pngWidth).Label("Width").OnChange(func() {
						if width, err := strconv.Atoi(d.preview.pngWidth); err == nil && width > 0 {
							d.preview.pngHeight = strconv.Itoa(max(1, int(math.Round(float64(width)/d.preview.ratio))))
						}
					})
				})
				ui.Column(c).Grow(1).Gap(3).Children(func() {
					ui.Text(c, "Height (px)")
					ui.TextInput(c.Key("png-height"), &d.preview.pngHeight).Label("Height").OnChange(func() {
						if height, err := strconv.Atoi(d.preview.pngHeight); err == nil && height > 0 {
							d.preview.pngWidth = strconv.Itoa(max(1, int(math.Round(float64(height)*d.preview.ratio))))
						}
					})
				})
			})
			width, _ := strconv.Atoi(d.preview.pngWidth)
			height, _ := strconv.Atoi(d.preview.pngHeight)
			valid := width > 0 && height > 0 && width <= documents.MaxSide && height <= documents.MaxSide
			if !valid {
				ui.Text(c, "Each side must be between 1 and 16,384 pixels.").Wrap()
			}
			ui.Row(c).Gap(8).Children(func() {
				ui.Spacer(c)
				ui.Button(c, "Cancel").OnClick(func() { d.preview.pngOpen = false })
				ui.PrimaryButton(c, "Choose File…").Disabled(!valid).OnClick(func() { d.exportPNG(width, height) })
			})
		})
	})
}

func (d *Desktop) exportPNG(width, height int) {
	scene, ready := d.preview.bridge.Snapshot()
	session := d.preview.session
	if !ready || session == nil || d.preview.pngJob != nil {
		return
	}
	d.preview.pngOpen = false
	d.chooseExport(session, "PNG", "PNG image", "", func(path string, err error) {
		if err == nil {
			err = d.startPNG(session.Context, session, scene, pngTarget{path: path, width: width, height: height, replace: true}, nil)
		}
		if !errors.Is(err, context.Canceled) {
			d.report(err)
		}
	})
}

func (d *Desktop) chooseExport(session *library.Session, format, filter, name string, complete func(string, error)) {
	if d.preview.choosingOutput || d.preview.svgJob != nil || d.closing {
		complete("", errors.New("the save dialog is unavailable"))
		return
	}
	entry := d.preview.entry
	extension := strings.ToLower(format)
	if name == "" {
		name = strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
	}
	filename := name + "." + extension
	for _, root := range session.Workspace.Roots {
		if root.ID == entry.RootID {
			filename = filepath.Join(root.Path, filepath.Dir(filepath.FromSlash(entry.Relative)), filename)
			break
		}
	}
	d.preview.choosingOutput = true
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: d.window, Title: "Export " + format, DefaultPath: filename,
			Filters: []mygo.FileFilter{{Name: filter, Extensions: []string{extension}}},
		})
		d.window.Update(func() {
			d.preview.choosingOutput = false
			if err == nil && (path == "" || d.closing || session.Context.Err() != nil) {
				err = context.Canceled
			}
			complete(path, err)
		})
	}()
}

type pngTarget struct {
	path          string
	width, height int
	replace       bool
	scope         *library.Session
}

func (d *Desktop) startPNG(ctx context.Context, session *library.Session, scene documents.Scene, target pngTarget,
	complete func(error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.preview.pngJob != nil || d.preview.svgJob != nil {
		return errors.New("another export is in progress")
	}
	if d.preview.exportWeb == nil {
		view, err := d.window.NewWebView(mygo.WebViewOptions{
			Page: mygo.PageOptions{Untrusted: true, BackgroundThrottling: mygo.ThrottlingOff},
		})
		if err != nil {
			return err
		}
		d.preview.exportWeb = view
	}
	end, err := session.BeginWork()
	if err != nil {
		return err
	}
	deadline, cancel := context.WithTimeout(ctx, 5*time.Minute)
	stop := context.AfterFunc(session.Context, cancel)
	job, err := documents.NewPNGJob(deadline, scene, target.width, target.height)
	if err != nil {
		stop()
		cancel()
		end()
		return err
	}
	page := d.preview.exportWeb.Page()
	if err := d.preview.bridge.StartPNG(page, job); err != nil {
		job.Cancel()
		stop()
		cancel()
		end()
		return err
	}
	d.preview.pngJob, d.preview.exportProgress = job, 0
	d.preview.pngOwner = d.preview.owner
	off := page.OnDidFailLoad(func(err *mygo.LoadError) {
		job.Fail(errors.New(err.Description))
	})
	if err := page.LoadURL("gasset-png://localhost/?epoch=" + rand.Text()); err != nil {
		job.Fail(err)
	}
	go keepPNGPageActive(deadline, page)
	live := session.StartTask(deadline, tasks.Spec{
		Kind: "export.png", Target: filepath.Base(target.path), Phase: "rendering", Unit: "percent",
	}, job.Cancel)
	live.Update("rendering", 0, int64(target.height))
	go func() {
		defer end()
		defer live.Finish()
		defer cancel()
		defer stop()
		defer off()
		err := job.Save(target.path, target.replace, target.scope, func(rows int) {
			live.Update("rendering", int64(rows), int64(target.height))
			d.window.Update(func() {
				if d.preview.pngJob == job {
					d.preview.exportProgress = rows * 100 / target.height
				}
			})
		})
		d.preview.bridge.FinishPNG(job)
		d.window.Update(func() {
			d.preview.pngJob = nil
			d.preview.pngOwner = sdk.OwnerRef{}
			d.report(err)
			if err == nil {
				d.status = "Saved " + filepath.Base(target.path)
			}
			if complete != nil {
				complete(err)
			}
		})
	}()
	return nil
}

// The export WebView is offscreen. Periodic evaluation keeps its raster work
// scheduled when the native WebView suspends an unseen page.
func keepPNGPageActive(ctx context.Context, page *mygo.Page) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = page.EvalContext(ctx, "document.readyState")
		}
	}
}

func (d *Desktop) documentBody(c *ui.Context) {
	if d.preview.source && d.preview.renderer != "mermaid" {
		ui.Scroll(c).Grow(1).Padding(10).Children(func() {
			ui.Text(c, d.preview.body).Selectable()
		})
		return
	}
	if d.preview.web != nil {
		view := ui.WebView(c.Key("graphic-document"), d.preview.web).Grow(1).FillWidth()
		if !d.preview.ready {
			view.Opacity(0)
		}
	}
	if d.preview.full && d.preview.renderer == "mermaid" {
		return
	}
	if d.preview.loading {
		status := "Rendering…"
		if d.preview.renderer == "mermaid" {
			key := "loading"
			if d.preview.ready {
				key = "updating"
			}
			status = surfaceLabel(c.Locale(), diagramKey(d.preview.diagramKind(), key))
		}
		ui.Text(c, status).Padding(8)
	} else if d.preview.diagnostic != "" {
		ui.Row(c).Padding(8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("preview-diagnostic"), d.preview.diagnostic).Wrap().Grow(1)
			retry := "Retry"
			if d.preview.renderer == "mermaid" {
				retry = directoryLabel(c, "retry")
			}
			ui.Button(c, retry).OnClick(func() {
				switch d.preview.renderer {
				case "uipreview":
					d.refreshArtboardPreview(d.preview.session)
				case "mermaid":
					d.refreshDiagramPreview()
				default:
					d.openPreviewScreen(d.preview.pane, d.preview.entry, d.preview.quick, d.preview.screen)
				}
			})
		})
	}
}

func (d *Desktop) previewAction(action string) {
	if d.preview.web != nil && d.preview.ready {
		if action == "find" {
			d.preview.web.Focus()
		}
		d.report(d.preview.bridge.Viewport(d.preview.web.Page(), documents.ViewportRequest{Action: action, Revision: d.preview.revision}))
	}
}
