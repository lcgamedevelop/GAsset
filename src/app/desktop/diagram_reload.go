package desktop

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type diagramSourceWatch struct {
	stop    func()
	waiters []func(error)
}

func (preview *previewState) diagramKind() string {
	if preview.markdown != nil {
		return preview.markdown.kind
	}
	if preview.entry.Type.ID == "mindmap" {
		return "mindmap"
	}
	return "class"
}

func (d *Desktop) watchDiagramSource(session *library.Session, entry library.Entry) {
	watch := &diagramSourceWatch{}
	stop, err := session.SubscribeSourceChanges(entry.RootID, entry.Relative, func() {
		d.window.Update(func() {
			if !d.closing && d.preview.diagramWatch == watch && d.preview.session == session {
				d.reloadDiagramPreview(false)
			}
		})
	})
	if err == nil {
		watch.stop = stop
	}
	d.preview.diagramWatch = watch
	// Verify the live snapshot once after the initial render to cover the interval
	// between selecting a revision and subscribing to source changes.
	d.preview.reloadPending = true
}

func (d *Desktop) stopDiagramWatch() {
	if watch := d.preview.diagramWatch; watch != nil {
		d.preview.diagramWatch = nil
		if watch.stop != nil {
			watch.stop()
		}
		watch.finish(context.Canceled)
	}
}

func (d *Desktop) finishPendingPreviewReload() {
	preview := &d.preview
	if d.closing || preview.session == nil || !preview.reloadPending || preview.loading || preview.reloading {
		return
	}
	switch preview.renderer {
	case "mermaid":
		if preview.markdownRequest == nil && (preview.markdown == nil || !preview.markdown.reading) {
			d.reloadDiagramPreview(false)
		}
	case "uipreview":
		preview.reloadPending = false
		d.refreshArtboardPreview(preview.session)
	}
}

func (d *Desktop) refreshDiagramPreview() { d.reloadDiagramPreview(true) }

func (d *Desktop) refreshDiagramPreviewAndWait(complete func(error)) {
	if watch := d.preview.diagramWatch; watch != nil && d.preview.web != nil {
		watch.waiters = append(watch.waiters, complete)
		d.refreshDiagramPreview()
		return
	}
	complete(errInactiveDiagramView)
}

func (w *diagramSourceWatch) finish(err error) {
	waiters := w.waiters
	w.waiters = nil
	for _, complete := range waiters {
		complete(err)
	}
}

func (d *Desktop) finishDiagramRefresh(err error) {
	preview := &d.preview
	if watch := preview.diagramWatch; watch != nil && !preview.loading && !preview.reloading && !preview.reloadPending {
		watch.finish(err)
	}
}

func (d *Desktop) reloadDiagramPreview(manual bool) {
	preview := &d.preview
	view, session, pane, revision := preview.markdown, preview.session, preview.pane, preview.revision
	if d.closing || preview.renderer != "mermaid" || session == nil || preview.web == nil ||
		(!preview.full && !preview.quick) || d.paneSession(pane) != session {
		return
	}
	if preview.loading || preview.reloading || preview.markdownRequest != nil || view != nil && view.reading {
		preview.reloadPending = true
		return
	}
	preview.reloading, preview.reloadPending = true, false
	if view != nil {
		d.readMarkdownView(d.context, view, "", func(document documents.MarkdownDiagrams, err error) {
			if !d.currentDiagramReload(session, pane, revision) || preview.markdown != view {
				return
			}
			body := preview.body
			if err == nil {
				index := documents.RelocateMarkdownDiagram(view.document, view.index, document)
				if index >= 0 {
					view.document, view.index = document, index
					body = document.Blocks[index].Body
				} else {
					err = library.ErrSourceRevision
				}
			}
			d.finishDiagramReload(body, err, manual)
		})
		return
	}
	entry := preview.entry
	root, mounted := d.paneRoot(pane, entry.RootID)
	if !mounted {
		d.finishDiagramReload("", errors.New("the diagram source is outside the workspace"), manual)
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		d.finishDiagramReload("", err, manual)
		return
	}
	go func() {
		defer end()
		snapshot, err := root.ReadSourceSnapshot(session.Context, entry.Relative, documents.SourceLimit)
		d.window.Update(func() {
			if d.currentDiagramReload(session, pane, revision) {
				d.finishDiagramReload(string(snapshot.Body), err, manual)
			}
		})
	}()
}

func (d *Desktop) currentDiagramReload(session *library.Session, pane *browser, revision string) bool {
	preview := &d.preview
	provider, enabled := d.providers.Find(preview.owner.ProviderID)
	return !d.closing && preview.revision == revision && d.paneSession(pane) == session &&
		enabled && provider.Generation == preview.owner.Generation
}

func (d *Desktop) finishDiagramReload(body string, err error, manual bool) {
	preview := &d.preview
	preview.reloading = false
	if err != nil {
		if !errors.Is(err, library.ErrSourceRevision) || preview.markdown == nil {
			preview.diagnostic = err.Error()
		} else {
			preview.diagnostic = d.markdownProblem(preview.markdown, err)
		}
	} else if preview.ready && body == preview.diagramRenderedBody {
		preview.body, preview.diagnostic = body, ""
	} else if body != preview.body || manual {
		preview.body, preview.diagnostic = body, ""
		preview.loading = true
		preview.revision = rand.Text()
		d.presentPreview(preview.web.Page(), documents.Source{Kind: "mermaid", Body: body,
			PreserveViewport: preview.ready}, preview.revision)
	}
	d.finishDiagramRefresh(err)
	d.finishPendingPreviewReload()
}
