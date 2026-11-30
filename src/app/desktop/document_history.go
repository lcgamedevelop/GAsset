package desktop

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type documentReturn uint8

const (
	returnToFiles documentReturn = iota + 1
	returnToHistory
)

type documentHistoryView struct {
	rows     []library.DocumentHistoryEntry
	limit    int
	selected int
	loading  bool
	problem  error
	cancel   context.CancelFunc
	request  uint64
	open     uint64
	list     ui.ListState
}

func (d *Desktop) historyView(pane *browser) *documentHistoryView {
	if pane.documentHistory == nil {
		pane.documentHistory = make(map[string]*documentHistoryView)
	}
	view := pane.documentHistory[pane.kind]
	if view == nil {
		view = &documentHistoryView{limit: documents.DefaultHistoryLimit, selected: -1}
		pane.documentHistory[pane.kind] = view
	}
	return view
}

func (d *Desktop) documentProviderCurrent(session *library.Session, document documents.HistoryDocument, generation string) bool {
	resource, provider, enabled := d.providers.ResourceType(document.Provider, document.Kind)
	return enabled && provider.Builtin && provider.Generation == generation && resource.Renderer == document.Renderer &&
		session != nil && session.Context.Err() == nil && d.providers.ScopeAvailable(session.Scope())
}

func (d *Desktop) documentHistoryActive(pane *browser, session *library.Session, document documents.HistoryDocument, generation string) bool {
	return !d.closing && !d.pluginUI.show && !d.git.show && d.remote.active == "" &&
		pane != nil && pane == d.browser() && d.paneSession(pane) == session &&
		pane.kind == document.Kind && pane.collectionProvider == document.Provider && !pane.browsingDocuments &&
		!d.preview.full && !d.preview.quick && d.preview.markdown == nil &&
		d.documentProviderCurrent(session, document, generation)
}

func (d *Desktop) readDocumentHistory(ctx context.Context, session *library.Session, document documents.HistoryDocument) (int, []library.DocumentHistoryEntry, error) {
	preference, _ := d.runtime.History.Snapshot(document.Provider)
	rows, err := session.RecentDocumentHistory(ctx, document.Provider, document.Kind, preference.Limit)
	return preference.Limit, rows, err
}

func (d *Desktop) refreshDocumentHistory(pane *browser, session *library.Session) {
	document, supported := documents.HistoryProvider(pane.collectionProvider)
	if d.runtime.History == nil || !supported || pane.kind != document.Kind {
		return
	}
	_, provider, enabled := d.providers.ResourceType(document.Provider, document.Kind)
	if !enabled || !d.documentProviderCurrent(session, document, provider.Generation) {
		return
	}
	view := d.historyView(pane)
	if view.cancel != nil {
		view.cancel()
	}
	ctx, cancel := context.WithCancel(session.Context)
	view.request++
	request := view.request
	view.cancel, view.loading, view.problem = cancel, true, nil
	go func() {
		defer cancel()
		limit, rows, err := d.readDocumentHistory(ctx, session, document)
		d.window.Update(func() {
			if view.request != request || d.closing {
				return
			}
			view.cancel, view.loading = nil, false
			if pane.kind != document.Kind || pane.browsingDocuments || d.paneSession(pane) != session ||
				!d.documentProviderCurrent(session, document, provider.Generation) {
				return
			}
			if err != nil {
				view.problem = err
				return
			}
			var selected int64
			if view.selected >= 0 && view.selected < len(view.rows) {
				selected = view.rows[view.selected].ID
			}
			view.limit, view.rows = limit, rows
			view.selected = slices.IndexFunc(rows, func(row library.DocumentHistoryEntry) bool { return row.ID == selected })
		})
	}()
}

func (d *Desktop) browseDocumentFolders(pane *browser) {
	d.cancelDocumentResume()
	pane.browsingDocuments = true
	if view := pane.documentHistory[pane.kind]; view != nil {
		view.open++
		if view.cancel != nil {
			view.cancel()
		}
	}
	d.refreshPane(pane)
}

func (d *Desktop) showDocumentHistory(pane *browser) {
	d.cancelDocumentResume()
	pane.browsingDocuments = false
	d.refreshPane(pane)
}

func (d *Desktop) openDocumentHistory(ctx context.Context, pane *browser, id int64, complete func(diagramPresentation, error)) {
	session := d.paneSession(pane)
	document, supported := documents.HistoryProvider(pane.collectionProvider)
	_, provider, enabled := d.providers.ResourceType(document.Provider, document.Kind)
	if id < 1 || !supported || !enabled || session == nil ||
		!d.documentHistoryActive(pane, session, document, provider.Generation) {
		complete(diagramPresentation{}, library.ErrDocumentHistoryUnavailable)
		return
	}
	d.cancelDocumentResume()
	view := d.historyView(pane)
	view.open++
	sequence := view.open
	current := func() bool {
		return view.open == sequence && ctx.Err() == nil && d.documentHistoryActive(pane, session, document, provider.Generation)
	}
	go func() {
		query, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(session.Context, cancel)
		defer stop()
		row, entry, err := session.ResolveDocumentHistory(query, document.Provider, document.Kind, id)
		d.window.Update(func() {
			if !current() {
				complete(diagramPresentation{}, context.Canceled)
				return
			}
			if err != nil {
				d.refreshDocumentHistory(pane, session)
				complete(diagramPresentation{}, err)
				return
			}
			if isMarkdownDiagramSource(entry) && diagramKind(document.Kind) {
				d.openDiagramSourceIf(ctx, pane, entry, document.Provider, document.Kind, row.SourceRevision, row.BlockID,
					nil, current, func(result diagramPresentation, problem error) {
						if row.BlockID != "" && errors.Is(problem, library.ErrSourceRevision) && current() {
							d.openDiagramSourceIf(ctx, pane, entry, document.Provider, document.Kind, "", "", nil, current, complete)
							return
						}
						complete(result, problem)
					})
				return
			}
			if entry.Type.Provider != document.Provider || entry.Type.ID != document.Kind {
				complete(diagramPresentation{}, library.ErrDocumentHistoryUnavailable)
				return
			}
			d.openPreview(pane, entry, false)
			complete(diagramPresentation{Presentation: "full_window"}, nil)
		})
	}()
}

func (d *Desktop) recordDocumentOpen() {
	preview := &d.preview
	if preview.historyOpenRevision == "" || preview.historyOpenRevision != preview.revision ||
		!preview.ready || !preview.full || preview.diagnostic != "" ||
		preview.session == nil || d.paneSession(preview.pane) != preview.session {
		return
	}
	document, supported := documents.HistoryProvider(preview.owner.ProviderID)
	session, entry := preview.session, preview.entry
	if !supported || document.Renderer != preview.renderer || !d.documentProviderCurrent(session, document, preview.owner.Generation) {
		return
	}
	var blockID, sourceRevision string
	if view := preview.markdown; view != nil && isMarkdownDiagramSource(entry) {
		blockID, sourceRevision = view.document.Blocks[view.index].ID, view.document.Revision
	} else if entry.Type.ID != document.Kind || entry.Type.Provider != document.Provider {
		return
	}
	preview.historyOpenRevision = ""
	err := session.RecordDocumentOpen(document.Provider, entry, blockID, sourceRevision, time.Now(), func(err error) {
		d.window.Update(func() {
			if d.closing {
				return
			}
			pane := d.browser()
			if pane != nil && d.paneSession(pane) == session && pane.collectionProvider == document.Provider && !pane.browsingDocuments {
				d.refreshDocumentHistory(pane, session)
			}
			if err != nil && !errors.Is(err, context.Canceled) && d.paneSession(pane) == session {
				d.report(err)
			}
		})
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		d.report(err)
	}
}

func (d *Desktop) closeDocumentPreview() {
	pane, session, target := d.preview.pane, d.preview.session, d.preview.returnTo
	d.closePreview()
	if target == returnToHistory && d.paneSession(pane) == session && session != nil && !pane.browsingDocuments {
		d.refreshDocumentHistory(pane, session)
	}
}
