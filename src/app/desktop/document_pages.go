package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type documentPageState struct {
	browsingFolders bool
	viewer          *rememberedDocument
}

type rememberedDocument struct {
	entry          library.Entry
	root           library.Root
	owner          sdk.OwnerRef
	renderer       string
	full           bool
	source         bool
	pendingOpen    bool
	viewport       documents.ViewportPosition
	markdown       *markdownDiagramView
	screen         string
	artboardDirect bool
	artboardOrigin *diagramOrigin
	artboardTheme  artboardThemeMode
}

type documentResume struct {
	pane   *browser
	kind   string
	viewer *rememberedDocument
	cancel context.CancelFunc
}

func (d *Desktop) suspendDocumentPage() {
	if pane := d.browser(); pane != nil && !d.git.show && d.remote.active == "" {
		pane.pathNav.stopSuggestions()
		pane.pathNav.stopRequest()
		page := documentPageState{browsingFolders: pane.browsingDocuments}
		if pending := d.documentResume; pending != nil && pending.pane == pane && pending.kind == pane.kind {
			page.viewer = pending.viewer
		} else {
			page.viewer = d.rememberDocument(pane)
		}
		if pane.documentPages == nil {
			pane.documentPages = make(map[string]documentPageState)
		}
		pane.documentPages[pane.kind] = page
	}
	d.closePreview()
}

func (d *Desktop) rememberDocument(pane *browser) *rememberedDocument {
	preview := &d.preview
	if preview.pane != pane || preview.quick ||
		!(preview.full && (preview.renderer == "mermaid" || preview.renderer == "uipreview") ||
			preview.markdown != nil && preview.markdown.chooser) {
		return nil
	}
	root, mounted := d.paneRoot(pane, preview.entry.RootID)
	if !mounted || preview.session == nil || d.paneSession(pane) != preview.session {
		return nil
	}
	viewer := &rememberedDocument{
		entry: preview.entry, root: root, owner: preview.owner, renderer: preview.renderer,
		full: preview.full, source: preview.source, screen: preview.screen,
		artboardDirect: preview.artboardDirect, artboardOrigin: preview.artboardOrigin, artboardTheme: pane.artboardTheme,
		pendingOpen: preview.full && preview.loading && preview.revision != "" && preview.historyOpenRevision == preview.revision,
	}
	if view := preview.markdown; view != nil {
		saved := *view
		saved.reading = false
		viewer.markdown = &saved
	}
	viewer.viewport = preview.initialViewport
	if preview.ready {
		if preview.renderer == "uipreview" {
			viewer.viewport = preview.bridge.CanvasViewport(preview.revision).Position()
		} else if preview.diagramPosition.Scale > 0 {
			viewer.viewport = preview.diagramPosition
		}
	}
	return viewer
}

func (d *Desktop) cancelDocumentResume() {
	if pending := d.documentResume; pending != nil {
		d.documentResume = nil
		pending.cancel()
	}
}

func (d *Desktop) resumeDocumentPage(pane *browser) {
	if pane == nil || d.closing || d.session == nil || d.git.show || d.shellPage == "git" || d.remote.active != "" ||
		!d.featureAvailable(d.shellPage) ||
		d.preview.full || d.preview.quick || d.preview.markdown != nil || d.preview.markdownRequest != nil || d.documentResume != nil {
		return
	}
	page := pane.documentPages[pane.kind]
	session := d.paneSession(pane)
	if page.viewer == nil || session == nil {
		return
	}
	viewer := page.viewer
	page.viewer = nil
	pane.documentPages[pane.kind] = page
	root, mounted := d.paneRoot(pane, viewer.root.ID)
	if !mounted || root.Path != viewer.root.Path || viewer.owner.Scope != session.Scope() || !d.rememberedProviderCurrent(viewer) {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(session.Context)
	pending := &documentResume{pane: pane, kind: pane.kind, viewer: viewer, cancel: cancel}
	d.documentResume = pending
	place := pane.place
	go func() {
		defer end()
		entry, err := readRememberedEntry(ctx, session, viewer, root)
		var document documents.MarkdownDiagrams
		if err == nil && viewer.markdown != nil {
			document, err = documents.ReadDiagramSource(ctx, root, entry, viewer.markdown.kind, "")
		}
		d.window.Update(func() {
			if d.documentResume != pending {
				return
			}
			canceled := ctx.Err() != nil
			d.cancelDocumentResume()
			if canceled || d.closing || d.browser() != pane || d.git.show || d.remote.active != "" || !d.featureAvailable(d.shellPage) ||
				pane.kind != pending.kind || pane.place != place || d.paneSession(pane) != session || !d.rememberedProviderCurrent(viewer) {
				return
			}
			if err != nil {
				d.report(err)
				return
			}
			if viewer.markdown != nil {
				d.resumeMarkdownDocument(pane, session, viewer, entry, document)
				return
			}
			if viewer.renderer == "uipreview" {
				pane.artboardTheme = viewer.artboardTheme
			}
			d.loadPreviewWithState(session.Context, pane, entry, false, viewer.screen, viewer.artboardDirect, viewer.artboardOrigin, viewer, nil)
		})
	}()
}

func (d *Desktop) rememberedProviderCurrent(viewer *rememberedDocument) bool {
	provider, enabled := d.providers.Find(viewer.owner.ProviderID)
	return enabled && provider.Generation == viewer.owner.Generation && d.providers.ScopeAvailable(viewer.owner.Scope)
}

func readRememberedEntry(ctx context.Context, session *library.Session, viewer *rememberedDocument, root library.Root) (library.Entry, error) {
	entry, err := session.Catalog.Find(ctx, viewer.entry.ID)
	if err != nil {
		return library.Entry{}, err
	}
	if entry.RootID != root.ID || entry.Relative != viewer.entry.Relative || entry.Directory || entry.Symlink || entry.Ignored ||
		entry.Type.ID != viewer.entry.Type.ID || entry.Type.Provider != viewer.entry.Type.Provider {
		return library.Entry{}, errors.New("the previous document is no longer available")
	}
	ignored, err := session.IsIgnored(ctx, root.ID, entry.Relative, false)
	if err != nil {
		return library.Entry{}, err
	}
	if ignored {
		return library.Entry{}, errors.New("the previous document is ignored")
	}
	file, err := root.OpenRegularFile(entry.Relative)
	if err != nil {
		return library.Entry{}, errors.New("the previous document is no longer available")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return library.Entry{}, err
	}
	if viewer.renderer == "mermaid" && viewer.markdown == nil && diagramKind(entry.Type.ID) && documents.Header(file) != entry.Type.ID {
		return library.Entry{}, errors.New("the previous document has changed diagram type")
	}
	entry.Size, entry.Modified = info.Size(), info.ModTime().UnixNano()
	return entry, ctx.Err()
}

func (d *Desktop) resumeMarkdownDocument(pane *browser, session *library.Session, viewer *rememberedDocument,
	entry library.Entry, document documents.MarkdownDiagrams) {
	view := *viewer.markdown
	index := documents.RelocateMarkdownDiagram(view.document, view.index, document)
	if len(document.Blocks) == 0 {
		d.report(errors.New(diagramKey(view.kind, "empty")))
		return
	}
	view.pane, view.session = pane, session
	view.entry, view.document, view.place = entry, document, pane.place
	d.preview.markdown = &view
	d.preview.entry, d.preview.pane, d.preview.session, d.preview.owner = entry, pane, session, view.owner
	if !viewer.full || index < 0 {
		view.chooser = true
		view.index = -1
		return
	}
	_, err := d.presentMarkdownBlockWithState(&view, index, viewer)
	d.report(err)
}

func (d *Desktop) applyRememberedDocument(viewer *rememberedDocument) {
	d.preview.source = viewer.source
	d.preview.initialViewport = viewer.viewport
	d.preview.diagramPosition = viewer.viewport
	if !viewer.pendingOpen {
		d.preview.historyOpenRevision = ""
	}
}
