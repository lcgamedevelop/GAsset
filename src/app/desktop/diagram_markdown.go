package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var diagramKinds = []struct{ provider, kind string }{
	{"class-diagrams", "class"},
	{"mind-maps", "mindmap"},
}

type markdownDiagramView struct {
	pane     *browser
	session  *library.Session
	root     library.Root
	entry    library.Entry
	owner    sdk.OwnerRef
	kind     string
	place    library.ViewState
	origin   *diagramOrigin
	document documents.MarkdownDiagrams
	index    int
	chooser  bool
	reading  bool
	problem  string
}

type diagramPresentation struct {
	Locator      *documents.DiagramLocator `json:"locator,omitempty"`
	Presentation string                    `json:"presentation"`
}

func isMarkdownDiagramSource(entry library.Entry) bool {
	return entry.ID > 0 && !entry.Directory && !entry.Symlink && !entry.Ignored &&
		strings.EqualFold(filepath.Ext(entry.Relative), ".md")
}

func (m *markdownDiagramView) locator() *documents.DiagramLocator {
	return &documents.DiagramLocator{ResourceID: strconv.FormatInt(m.entry.ID, 10),
		BlockID: m.document.Blocks[m.index].ID, FileRevision: m.document.Revision}
}

func diagramKey(kind, key string) string { return "gasset.diagram." + kind + "." + key }

func (d *Desktop) markdownDiagramActions(c *ui.Context, menu *ui.Menu, pane *browser, entry library.Entry) {
	if !isMarkdownDiagramSource(entry) || pane.kind != "" {
		return
	}
	for _, diagram := range diagramKinds {
		if _, _, enabled := d.providers.ResourceType(diagram.provider, diagram.kind); enabled &&
			menu.Item(surfaceLabel(c.Locale(), diagramKey(diagram.kind, "open_resource"))).
				ID("open-in-"+diagram.provider).Chosen() {
			d.openMarkdownResource(d.context, pane, entry, diagram.provider, diagram.kind, "", "", d.reportDiagramOpen)
		}
	}
}

func (d *Desktop) reportDiagramOpen(_ diagramPresentation, err error) {
	if !errors.Is(err, context.Canceled) {
		d.report(err)
	}
}

func (d *Desktop) openMarkdownResource(ctx context.Context, pane *browser, entry library.Entry,
	provider, kind, expected, blockID string, complete func(diagramPresentation, error)) {
	if !isMarkdownDiagramSource(entry) {
		complete(diagramPresentation{}, errors.New("the Markdown source is unavailable"))
		return
	}
	d.openDiagramSource(ctx, pane, entry, provider, kind, expected, blockID, nil, complete)
}

func (d *Desktop) openDiagramSource(ctx context.Context, pane *browser, entry library.Entry,
	provider, kind, expected, blockID string, origin *diagramOrigin, complete func(diagramPresentation, error)) {
	d.openDiagramSourceIf(ctx, pane, entry, provider, kind, expected, blockID, origin, nil, complete)
}

func (d *Desktop) openDiagramSourceIf(ctx context.Context, pane *browser, entry library.Entry,
	provider, kind, expected, blockID string, origin *diagramOrigin, current func() bool,
	complete func(diagramPresentation, error)) {
	root, mounted := d.paneRoot(pane, entry.RootID)
	session := d.paneSession(pane)
	_, owner, enabled := d.providers.ResourceType(provider, kind)
	if !mounted || session == nil || !enabled || entry.ID <= 0 || entry.Directory || entry.Ignored || entry.Symlink {
		complete(diagramPresentation{}, errors.New("the diagram source or provider is unavailable"))
		return
	}
	d.cancelDocumentResume()
	if view := d.preview.markdown; view != nil && blockID != "" && view.chooser && !d.preview.full &&
		view.pane == pane && view.entry.ID == entry.ID && view.kind == kind && view.document.Revision == expected {
		index := slices.IndexFunc(view.document.Blocks, func(block documents.MarkdownDiagram) bool { return block.ID == blockID })
		d.openMarkdownBlockIf(ctx, view, index, current, complete)
		return
	}
	view := &markdownDiagramView{pane: pane, session: session, root: root, entry: entry, kind: kind,
		owner: sdk.OwnerRef{ProviderID: owner.ID, Generation: owner.Generation, Scope: session.Scope()},
		place: pane.place, index: -1, origin: origin}
	d.preview.markdownRequest = view
	d.readMarkdownView(ctx, view, expected, func(document documents.MarkdownDiagrams, err error) {
		if d.preview.markdownRequest == view {
			d.preview.markdownRequest = nil
		}
		if err == nil && current != nil && !current() {
			err = context.Canceled
		}
		if err != nil {
			complete(diagramPresentation{}, err)
			d.finishPendingPreviewReload()
			return
		}
		if len(document.Blocks) == 0 {
			complete(diagramPresentation{}, errors.New(diagramKey(kind, "empty")))
			d.finishPendingPreviewReload()
			return
		}
		index := 0
		if blockID != "" {
			index = slices.IndexFunc(document.Blocks, func(block documents.MarkdownDiagram) bool { return block.ID == blockID })
			if index < 0 {
				complete(diagramPresentation{}, library.ErrSourceRevision)
				d.finishPendingPreviewReload()
				return
			}
		}
		d.closePreview()
		d.focusFilePane(pane)
		view.document = document
		d.preview.markdown = view
		d.preview.entry, d.preview.pane, d.preview.session, d.preview.owner = entry, pane, session, view.owner
		if blockID == "" && len(document.Blocks) > 1 {
			view.chooser = true
			complete(diagramPresentation{Presentation: "pane"}, nil)
			return
		}
		complete(d.presentMarkdownBlock(view, index))
	})
}

func (d *Desktop) readMarkdownView(ctx context.Context, view *markdownDiagramView, expected string,
	complete func(documents.MarkdownDiagrams, error)) {
	if view.reading {
		complete(documents.MarkdownDiagrams{}, errors.New("the diagram source is already being read"))
		return
	}
	end, err := view.session.BeginWork()
	if err != nil {
		complete(documents.MarkdownDiagrams{}, err)
		return
	}
	view.reading = true
	go func() {
		readContext, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(view.session.Context, cancel)
		document, err := documents.ReadDiagramSource(readContext, view.root, view.entry, view.kind, expected)
		stop()
		cancel()
		end()
		d.window.Update(func() {
			view.reading = false
			owner, active := d.providers.Find(view.owner.ProviderID)
			current := d.preview.markdown == view || d.preview.markdownRequest == view
			if d.closing || !current || d.paneSession(view.pane) != view.session ||
				view.pane.place != view.place || !active || owner.Generation != view.owner.Generation ||
				view.origin != nil && (view.origin.browser.location != view.origin.location || view.pane.kind != view.kind) {
				complete(documents.MarkdownDiagrams{}, context.Canceled)
				return
			}
			if ctx.Err() != nil {
				complete(documents.MarkdownDiagrams{}, ctx.Err())
				return
			}
			complete(document, err)
			if d.preview.markdown == view {
				d.finishPendingPreviewReload()
			}
		})
	}()
}

func (d *Desktop) presentMarkdownBlock(view *markdownDiagramView, index int) (diagramPresentation, error) {
	return d.presentMarkdownBlockWithState(view, index, nil)
}

func (d *Desktop) presentMarkdownBlockWithState(view *markdownDiagramView, index int, remembered *rememberedDocument) (diagramPresentation, error) {
	view.index, view.problem = index, ""
	page := d.beginPreview(view.pane, view.session, view.entry, view.owner, "mermaid", false, "")
	if page == nil {
		return diagramPresentation{}, errors.New(d.preview.diagnostic)
	}
	if remembered != nil {
		d.applyRememberedDocument(remembered)
	}
	d.preview.body = view.document.Blocks[index].Body
	d.presentPreview(page, documents.Source{Kind: "mermaid", Body: d.preview.body}, d.preview.revision)
	return diagramPresentation{Locator: view.locator(), Presentation: "full_window"}, nil
}

func (d *Desktop) openMarkdownBlock(ctx context.Context, view *markdownDiagramView, index int,
	complete func(diagramPresentation, error)) {
	d.openMarkdownBlockIf(ctx, view, index, nil, complete)
}

func (d *Desktop) openMarkdownBlockIf(ctx context.Context, view *markdownDiagramView, index int,
	current func() bool, complete func(diagramPresentation, error)) {
	if index < 0 || index >= len(view.document.Blocks) {
		complete(diagramPresentation{}, library.ErrSourceRevision)
		return
	}
	revision := d.preview.revision
	d.readMarkdownView(ctx, view, view.document.Revision, func(document documents.MarkdownDiagrams, err error) {
		if d.preview.revision != revision || current != nil && !current() {
			complete(diagramPresentation{}, context.Canceled)
			return
		}
		if err != nil {
			if d.preview.markdown == view && !errors.Is(err, context.Canceled) {
				view.problem = d.markdownProblem(view, err)
				if d.preview.full {
					d.preview.diagnostic = view.problem
				}
			}
			complete(diagramPresentation{}, err)
			return
		}
		view.document = document
		complete(d.presentMarkdownBlock(view, index))
	})
}

func (d *Desktop) markdownProblem(view *markdownDiagramView, err error) string {
	if errors.Is(err, library.ErrSourceRevision) {
		return surfaceLabel(d.pluginUI.settings.values.Language, diagramKey(view.kind, "moved"))
	}
	return err.Error()
}

func (d *Desktop) diagramBack() {
	view := d.preview.markdown
	if view == nil || !view.chooser || !d.preview.full {
		d.closeDocumentPreview()
		if view != nil && view.origin != nil && view.origin.browser.dirty {
			d.refreshPane(view.pane)
		}
		return
	}
	// Keep the ordered chooser and its originating Files pane.
	d.stopDiagramWatch()
	d.cancelDiagramViewport()
	d.preview.markdownRequest = nil
	d.preview.full, d.preview.ready, d.preview.loading = false, false, false
	d.preview.reloadPending = false
	d.preview.revision, d.preview.body, d.preview.diagnostic = "", "", ""
	d.preview.bridge.Clear()
}

func (d *Desktop) markdownChooser(c *ui.Context, view *markdownDiagramView) {
	if d.browser() == view.pane {
		d.workspaceShortcut(c, 0, ui.KeyEscape, d.diagramBack)
	}
	ui.Column(c.Key("diagram-choices")).Fill().MinWidth(0).Padding(8).Gap(4).Children(func() {
		back := surfaceLabel(c.Locale(), diagramKey(view.kind, "back"))
		diagramTextButton(c, "diagram-choices-back", back, false).FillWidth().Justify(ui.Start).OnClick(d.diagramBack)
		ui.Scroll(c.Key("diagram-entries")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for index, block := range view.document.Blocks {
					key := strconv.Itoa(index)
					ui.Row(c.Key("diagram-entry-" + key)).Height(28).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
						diagramToolbarButton(c, "diagram-open-"+key, block.Title, view.reading).
							Width(260).MinWidth(0).Shrink(1).Padding(0, 10).Justify(ui.Start).Children(func() {
							ui.Text(c, block.Title).SingleLine().MinWidth(0).TextColor(c.Theme().TextMuted).
								Role(ui.RoleNone).PassThrough()
						}).OnClick(func() {
							d.openMarkdownBlock(d.context, view, index, func(diagramPresentation, error) {})
						})
						ui.Text(c, fmt.Sprintf("%s:%d", view.entry.Relative, block.Line)).SingleLine().MinWidth(0).
							TextColor(c.Theme().TextMuted).TextAlign(ui.End).Grow(1)
					})
				}
			})
		})
		if view.problem != "" {
			ui.Text(c.Key("diagram-choices-problem"), view.problem).FillWidth()
		}
	})
}
