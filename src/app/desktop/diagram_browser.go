package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/diagramview"
)

const diagramPageSize = 36

type diagramLocation struct {
	root, directory, query string
	id                     string
	items                  []diagramview.CollectionItem
	cursor                 string
	selected               int
	grid                   bool
	loaded                 bool
	incomplete             bool
	problem                string
	rows                   ui.ListState
	tiles                  ui.GridState
}

type diagramBrowser struct {
	location *diagramLocation
	history  []*diagramLocation
	search   string
	loading  bool
	dirty    bool
	cancel   context.CancelFunc
	waiters  []func(error)
	revision uint64
}

type diagramOrigin struct {
	browser  *diagramBrowser
	location *diagramLocation
	key      string
}

func diagramKind(kind string) bool { return kind == "class" || kind == "mindmap" }

func directoryBrowserKind(kind string) bool { return kind == "artboard" || diagramKind(kind) }

func directoryLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.framework.directory."+key)
}

func (d *Desktop) diagramBrowserFor(pane *browser, session *library.Session) *diagramBrowser {
	view := pane.diagrams[pane.kind]
	if view == nil {
		if pane.diagrams == nil {
			pane.diagrams = make(map[string]*diagramBrowser)
		}
		view = &diagramBrowser{location: newDiagramLocation(defaultDiagramRoot(session), "", "")}
		pane.diagrams[pane.kind] = view
	}
	if view.location.root != "" && !slices.ContainsFunc(session.Workspace.Roots, func(root library.Root) bool {
		return root.ID == view.location.root && root.Path != ""
	}) {
		view.location, view.history, view.search = view.nextLocation(defaultDiagramRoot(session), "", ""), nil, ""
	}
	return view
}

func defaultDiagramRoot(session *library.Session) string {
	var only string
	for _, root := range session.Workspace.Roots {
		if root.Path == "" {
			continue
		}
		if only != "" {
			return ""
		}
		only = root.ID
	}
	return only
}

func newDiagramLocation(root, directory, query string) *diagramLocation {
	return &diagramLocation{root: root, directory: directory, query: query, id: rand.Text(), selected: -1}
}

func (v *diagramBrowser) nextLocation(root, directory, query string) *diagramLocation {
	location := newDiagramLocation(root, directory, query)
	location.grid = v.location.grid
	return location
}

func (l *diagramLocation) key(index int) string {
	item := l.items[index]
	if item.Entry.Directory && item.Entry.ID == 0 {
		return item.Entry.RootID
	}
	key := strconv.FormatInt(item.Entry.ID, 10)
	if l.query != "" && item.Locator.BlockID != "" {
		key += ":" + item.Locator.BlockID
	}
	return key
}

func (d *Desktop) refreshDiagramBrowser(pane *browser, session *library.Session) {
	view := d.diagramBrowserFor(pane, session)
	if d.preview.pane == pane && (d.preview.full || d.preview.markdown != nil && d.preview.markdown.chooser) {
		view.dirty = true
		return
	}
	if view.loading && session.Status().Running && !view.location.loaded {
		return
	}
	d.loadDiagramPage(pane, view, true, nil)
}

func (d *Desktop) loadDiagramPage(pane *browser, view *diagramBrowser, refresh bool, complete func(error)) {
	finish := func(err error) {
		if complete != nil {
			complete(err)
		}
	}
	session := d.paneSession(pane)
	if session == nil || pane.diagrams[pane.kind] != view || d.closing {
		finish(context.Canceled)
		return
	}
	location := view.location
	if !refresh {
		if view.loading {
			if complete != nil {
				view.waiters = append(view.waiters, complete)
			}
			return
		}
		if location.cursor == "" || location.problem != "" || location.incomplete {
			finish(nil)
			return
		}
	}
	if view.cancel != nil {
		view.cancel()
	}
	view.finishPage(context.Canceled)
	view.revision++
	revision, provider, kind := view.revision, pane.collectionProvider, pane.kind
	_, owner, available := d.providers.ResourceType(provider, kind)
	if !available {
		view.loading = false
		finish(context.Canceled)
		return
	}
	if location.root == "" && location.query == "" {
		var roots []diagramview.CollectionItem
		for _, root := range session.Workspace.Roots {
			if root.Path != "" {
				roots = append(roots, diagramview.CollectionItem{Entry: library.Entry{RootID: root.ID, Name: root.Label(), Directory: true}})
			}
		}
		location.setItems(roots, "", true)
		view.loading, view.dirty = false, false
		finish(nil)
		return
	}
	ctx, cancel := context.WithCancel(session.Context)
	view.cancel = cancel
	if complete != nil {
		view.waiters = append(view.waiters, complete)
	}
	query := diagramview.CollectionQuery{RootID: location.root, Directory: location.directory,
		Query: location.query, Cursor: location.cursor, Limit: diagramPageSize}
	want := 1
	if refresh {
		query.Cursor = ""
		want = max(1, len(location.items))
	}
	location.problem = ""
	view.loading, view.dirty = true, false
	go func() {
		defer cancel()
		var items []diagramview.CollectionItem
		var indexComplete bool
		var err error
		for {
			var page diagramview.CollectionPage
			page, indexComplete, err = queryDirectoryCollection(ctx, session, kind, query)
			if err != nil {
				break
			}
			items = append(items, page.Items...)
			lastCursor := query.Cursor
			query.Cursor = page.Cursor
			if len(items) >= want || query.Cursor == "" || query.Cursor == lastCursor || !indexComplete {
				break
			}
		}
		d.window.Update(func() {
			if view.revision != revision {
				return
			}
			view.loading = false
			current, enabled := d.providers.Find(provider)
			if d.closing || d.paneSession(pane) != session || pane.kind != kind || view.location != location ||
				!enabled || current.Generation != owner.Generation {
				view.finishPage(context.Canceled)
				return
			}
			if err != nil {
				if !refresh && (errors.Is(err, diagramview.ErrCollectionChanged) || errors.Is(err, library.ErrAssetCursorExpired)) {
					waiters := view.waiters
					view.waiters = nil
					d.loadDiagramPage(pane, view, true, func(err error) {
						for _, complete := range waiters {
							complete(err)
						}
					})
					return
				}
				if !errors.Is(err, context.Canceled) {
					location.problem = err.Error()
				}
				view.finishPage(err)
				return
			}
			location.setItems(items, query.Cursor, refresh)
			location.incomplete = !indexComplete
			view.finishPage(nil)
		})
	}()
}

func queryDirectoryCollection(ctx context.Context, session *library.Session, kind string,
	query diagramview.CollectionQuery) (diagramview.CollectionPage, bool, error) {
	if kind != "artboard" {
		page, err := diagramview.QueryCollection(ctx, session, kind, query)
		return page, true, err
	}
	limit := query.Limit
	if query.Query != "" {
		limit = 40
	}
	page, err := artboard.QueryCollection(ctx, session, artboard.CanvasListInput{
		RootID: query.RootID, Directory: query.Directory, Query: query.Query, Cursor: query.Cursor, Limit: limit,
	})
	if err != nil {
		return diagramview.CollectionPage{}, false, err
	}
	items := make([]diagramview.CollectionItem, 0, len(page.Entries))
	for _, entry := range page.Entries {
		items = append(items, diagramview.CollectionItem{Entry: entry})
	}
	return diagramview.CollectionPage{Items: items, Cursor: page.Cursor}, page.Complete, nil
}

func (v *diagramBrowser) finishPage(err error) {
	waiters := v.waiters
	v.waiters = nil
	for _, complete := range waiters {
		complete(err)
	}
}

func (l *diagramLocation) setItems(items []diagramview.CollectionItem, cursor string, replace bool) {
	if replace {
		var selected string
		if l.selected >= 0 && l.selected < len(l.items) {
			selected = l.key(l.selected)
		}
		l.items, l.selected = items, -1
		if selected != "" {
			for index := range l.items {
				if l.key(index) == selected {
					l.selected = index
					break
				}
			}
		}
	} else {
		l.items = append(l.items, items...)
	}
	l.cursor, l.loaded, l.incomplete, l.problem = cursor, true, false, ""
}

func (d *Desktop) showDiagramLocation(pane *browser, view *diagramBrowser, location *diagramLocation, complete func(error)) {
	if pending := d.documentResume; pending != nil && pending.pane == pane {
		d.cancelDocumentResume()
	}
	view.location, view.search = location, location.query
	d.loadDiagramPage(pane, view, true, complete)
}

func (d *Desktop) navigateDiagramFolder(pane *browser, view *diagramBrowser, root, directory string) {
	d.navigateDiagramFolderAndLoad(pane, view, root, directory, nil)
}

func (d *Desktop) navigateDiagramFolderAndLoad(pane *browser, view *diagramBrowser, root, directory string, complete func(error)) {
	current := view.location
	if current.root == root && current.directory == directory && current.query == "" {
		if complete != nil {
			view.completeCurrentPage(complete)
		}
		return
	}
	for i := len(view.history) - 1; i >= 0; i-- {
		previous := view.history[i]
		if previous.root == root && previous.directory == directory && previous.query == "" {
			view.history = view.history[:i]
			d.showDiagramLocation(pane, view, previous, complete)
			return
		}
	}
	if root == "" {
		view.history = nil
	} else {
		view.history = append(view.history, current)
	}
	d.showDiagramLocation(pane, view, view.nextLocation(root, directory, ""), complete)
}

func (d *Desktop) backDiagramFolder(pane *browser, view *diagramBrowser) {
	d.backDiagramFolderAndLoad(pane, view, nil)
}

func (d *Desktop) backDiagramFolderAndLoad(pane *browser, view *diagramBrowser, complete func(error)) {
	if end := len(view.history) - 1; end >= 0 {
		location := view.history[end]
		view.history = view.history[:end]
		d.showDiagramLocation(pane, view, location, complete)
		return
	}
	location := view.location
	if location.directory != "" {
		parent := path.Dir(location.directory)
		if parent == "." {
			parent = ""
		}
		d.showDiagramLocation(pane, view, view.nextLocation(location.root, parent, ""), complete)
	} else if session := d.paneSession(pane); location.root != "" && session != nil && defaultDiagramRoot(session) == "" {
		d.showDiagramLocation(pane, view, view.nextLocation("", "", ""), complete)
	} else if complete != nil {
		view.completeCurrentPage(complete)
	}
}

func (d *Desktop) searchDiagramFolder(pane *browser, view *diagramBrowser) {
	d.searchDiagramFolderAndLoad(pane, view, view.search, nil)
}

func (d *Desktop) searchDiagramFolderAndLoad(pane *browser, view *diagramBrowser, query string, complete func(error)) {
	location := view.location
	query = strings.TrimSpace(query)
	if query == location.query {
		if complete != nil {
			view.completeCurrentPage(complete)
		}
		return
	}
	if query == "" {
		d.backDiagramFolderAndLoad(pane, view, complete)
		return
	}
	if location.query == "" {
		view.history = append(view.history, location)
	}
	d.showDiagramLocation(pane, view, view.nextLocation(location.root, location.directory, query), complete)
}

func (v *diagramBrowser) completeCurrentPage(complete func(error)) {
	if v.loading {
		v.waiters = append(v.waiters, complete)
	} else if v.location.problem != "" {
		complete(errors.New(v.location.problem))
	} else {
		complete(nil)
	}
}

func (d *Desktop) submitDiagramItem(pane *browser, view *diagramBrowser, index int, step bool) {
	location := view.location
	if index < 0 || index >= len(location.items) {
		return
	}
	item := location.items[index]
	if item.Entry.Directory {
		d.navigateDiagramFolder(pane, view, item.Entry.RootID, item.Entry.Relative)
		return
	}
	d.openDiagramItem(d.context, pane, view, index, step, nil, func(result diagramPresentation, err error) {
		if err != nil && d.preview.full && d.preview.markdown != nil && !errors.Is(err, context.Canceled) {
			d.preview.diagnostic = d.markdownProblem(d.preview.markdown, err)
			return
		}
		d.reportDiagramOpen(result, err)
	})
}

func (d *Desktop) openDiagramItem(ctx context.Context, pane *browser, view *diagramBrowser, index int, step bool,
	current func() bool, complete func(diagramPresentation, error)) {
	location := view.location
	item := location.items[index]
	origin := &diagramOrigin{browser: view, location: location, key: location.key(index)}
	if pane.kind == "artboard" {
		if ctx.Err() != nil || current != nil && !current() {
			complete(diagramPresentation{}, context.Canceled)
			return
		}
		location.selected = index
		d.loadPreviewScreen(ctx, pane, item.Entry, false, "", false, origin, func(err error) {
			var diagnostic artboard.Diagnostic
			if errors.As(err, &diagnostic) {
				err = nil
			}
			complete(diagramPresentation{Presentation: "full_window"}, err)
		})
		return
	}
	blockID := ""
	if step || location.query != "" {
		blockID = item.Locator.BlockID
	}
	d.openDiagramSourceIf(ctx, pane, item.Entry, pane.collectionProvider, pane.kind,
		item.Locator.FileRevision, blockID, origin, current, complete)
}

func (o *diagramOrigin) neighbor(direction int) int {
	if o.browser.location != o.location || (direction != -1 && direction != 1) {
		return -1
	}
	for index := range o.location.items {
		if o.location.key(index) != o.key {
			continue
		}
		for index += direction; index >= 0 && index < len(o.location.items); index += direction {
			if !o.location.items[index].Entry.Directory {
				return index
			}
		}
		break
	}
	return -1
}

func (d *Desktop) canPageDiagramTarget(direction int) bool {
	view := d.preview.markdown
	if direction != 1 || view == nil || view.chooser || view.origin == nil || d.preview.markdownRequest != nil {
		return false
	}
	origin := view.origin
	return origin.browser.location == origin.location && !origin.browser.loading &&
		origin.location.problem == "" && origin.location.cursor != ""
}

func diagramItemName(location *diagramLocation, item diagramview.CollectionItem) string {
	if location.query == "" || item.Entry.Directory || item.Locator.BlockID == "" {
		return item.Entry.Name
	}
	if isMarkdownDiagramSource(item.Entry) {
		return fmt.Sprintf("%s · %s:%d", item.Title, item.Entry.Name, item.Line)
	}
	return item.Title
}
