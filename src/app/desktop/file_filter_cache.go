package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

type fileFilterCache struct {
	prepared       *fileFilterOptions
	attempt        *fileFilterAttempt
	started        bool
	indexRunning   bool
	refreshPending bool
	paused         bool
	catalogSeen    int64
	providersSeen  string
	searches       map[*browser]string
	searchPane     *browser
	searchQuery    string
}

type fileFilterOptions struct {
	groups            []fileFilterGroup
	providerRevision  string
	sessionGeneration string
	catalogRevision   int64
	complete, limited bool
}

type fileFilterGroup struct {
	key, provider, label   string
	extensions, selectable []string
}

func prepareFileFilterOptions(options plugins.FileExtensionOptions) *fileFilterOptions {
	prepared := &fileFilterOptions{
		providerRevision: options.TypesRevision, catalogRevision: options.CatalogRevision,
		complete: options.Complete, limited: options.Limited,
	}
	add := func(group fileFilterGroup, extensions []string) {
		seen := make(map[string]bool)
		for _, extension := range extensions {
			if seen[extension] {
				continue
			}
			seen[extension] = true
			group.extensions = append(group.extensions, extension)
			if library.FilterableExtension(extension) {
				group.selectable = append(group.selectable, extension)
			}
		}
		if len(group.extensions) > 0 {
			slices.Sort(group.selectable)
			prepared.groups = append(prepared.groups, group)
		}
	}
	for _, group := range options.Groups {
		var extensions []string
		for _, kind := range group.Types {
			extensions = append(extensions, kind.Extensions...)
		}
		add(fileFilterGroup{key: "group:" + group.PluginID, provider: group.PluginID, label: group.Label}, extensions)
	}
	add(fileFilterGroup{key: unregisteredFilterGroup}, options.Unregistered)
	return prepared
}

func (options *fileFilterOptions) matches(other *fileFilterOptions) bool {
	return options != nil && other != nil && options.catalogRevision == other.catalogRevision &&
		options.providerRevision == other.providerRevision && options.sessionGeneration == other.sessionGeneration
}

func (d *Desktop) prepareWorkspaceFileFilters(id string, open *sessionOpen) {
	if d.window == nil || d.providers == nil {
		return
	}
	cache := &open.fileFilters
	if !cache.started {
		cache.started, cache.indexRunning = true, open.value.Status().Running
		d.refreshWorkspaceFileFilters(id, open)
		return
	}
	d.queueLimitedFileFilterSearches(id, cache)
	d.runFileFilterTask(id, open)
}

func (d *Desktop) refreshWorkspaceFileFilters(id string, open *sessionOpen) {
	cache := &open.fileFilters
	cache.providersSeen = d.providers.Revision()
	cache.refreshPending, cache.paused = true, false
	d.runFileFilterTask(id, open)
}

func (d *Desktop) workspaceFileFilterIndexChanged(id string, open *sessionOpen, batch library.CatalogChangeBatch, status *library.ScanStatus) {
	cache := &open.fileFilters
	if !cache.started {
		return
	}
	if status != nil {
		cache.indexRunning = status.Running
	}
	catalogChanged := batch.Revision > cache.catalogSeen || batch.Revision == 0 && !batch.Empty()
	cache.catalogSeen = max(cache.catalogSeen, batch.Revision)
	if catalogChanged || status != nil && !status.Running {
		d.refreshWorkspaceFileFilters(id, open)
	}
}

func (cache *fileFilterCache) queueSearch(pane *browser, query string) {
	if query == "" || cache.prepared != nil && (!cache.prepared.limited || pane.fileFilter.hasPreparedSearch(cache.prepared, query)) {
		delete(cache.searches, pane)
		return
	}
	if cache.searches == nil {
		cache.searches = make(map[*browser]string)
	}
	cache.searches[pane] = query
}

func (d *Desktop) queueLimitedFileFilterSearches(id string, cache *fileFilterCache) {
	if cache.prepared == nil || !cache.prepared.limited {
		return
	}
	if group := d.filePanes[d.settings.Active]; group != nil {
		for _, pane := range group.browsers {
			if pane.workspaceID == id {
				cache.queueSearch(pane, strings.TrimSpace(pane.fileFilter.search))
			}
		}
	}
}

func (d *Desktop) requestFileFilterSearch(pane *browser) {
	if d.paneSession(pane) == nil {
		return
	}
	open := d.sessions[pane.workspaceID]
	if !open.fileFilters.started {
		return
	}
	cache := &open.fileFilters
	query := strings.TrimSpace(pane.fileFilter.search)
	cache.queueSearch(pane, query)
	if cache.searchPane != nil && (query != "" || cache.searchPane == pane && query != cache.searchQuery) {
		cache.paused = false
	}
	d.runFileFilterTask(pane.workspaceID, open)
}

func (d *Desktop) runFileFilterTask(id string, open *sessionOpen) {
	session := d.readyWorkspaceSession(id)
	if d.window == nil || session == nil || d.sessions[id] != open || d.closing {
		return
	}
	cache := &open.fileFilters
	if cache.paused {
		return
	}
	if task := cache.attempt; task != nil && task.state == workspaceTaskRunning {
		return
	}
	var pane *browser
	var query string
	kind := "extensions.prepare"
	if cache.refreshPending {
		cache.refreshPending = false
		if cache.prepared != nil {
			kind = "extensions.refresh"
		}
	} else {
		for candidate, search := range cache.searches {
			delete(cache.searches, candidate)
			if d.paneSession(candidate) == session && search == strings.TrimSpace(candidate.fileFilter.search) &&
				cache.prepared != nil && cache.prepared.limited && !candidate.fileFilter.hasPreparedSearch(cache.prepared, search) {
				pane, query = candidate, search
				break
			}
		}
		if pane == nil {
			return
		}
		kind = "extensions.search"
	}
	reschedule := func() {
		if pane == nil {
			cache.refreshPending = true
		} else if d.paneSession(pane) == session && query == strings.TrimSpace(pane.fileFilter.search) {
			cache.queueSearch(pane, query)
		}
	}
	task := &fileFilterAttempt{kind: kind}
	cache.attempt = task
	cache.searchPane, cache.searchQuery = pane, query
	task.canRetry = func() bool {
		if d.readyWorkspaceSession(id) != session {
			return false
		}
		return pane == nil || d.paneSession(pane) == session && query == strings.TrimSpace(pane.fileFilter.search)
	}
	d.runFileFilterAttempt(session, open, task, func() {
		if !task.retryAvailable() {
			return
		}
		cache.paused = false
		reschedule()
		d.runFileFilterTask(id, open)
	}, func(ctx context.Context) (func() error, error) {
		prepare := func() (*fileFilterOptions, error) {
			result, err := d.providers.FileExtensionOptions(ctx, session, library.Query{}, query, nil)
			if err != nil {
				return nil, err
			}
			options := prepareFileFilterOptions(result)
			options.sessionGeneration = session.Generation
			if len(session.Workspace.Roots) != 0 {
				revision, err := session.Catalog.Revision(ctx)
				if err != nil {
					return nil, err
				}
				if revision != options.catalogRevision {
					return nil, library.ErrExtensionIndexChanged
				}
			}
			return options, ctx.Err()
		}
		options, err := prepare()
		if extensionRevisionChanged(err) {
			options, err = prepare()
		}
		return func() error {
			if options.providerRevision != d.providers.Revision() {
				cache.refreshPending = true
				return plugins.ErrExtensionTypesChanged
			}
			if options.catalogRevision < open.published.Load() {
				cache.refreshPending = true
				return library.ErrExtensionIndexChanged
			}
			if pane == nil {
				cache.catalogSeen = max(cache.catalogSeen, options.catalogRevision)
				cache.prepared = options
				d.queueLimitedFileFilterSearches(id, cache)
			} else if d.paneSession(pane) == session && query == strings.TrimSpace(pane.fileFilter.search) {
				if !options.matches(cache.prepared) {
					cache.refreshPending = true
					return library.ErrExtensionIndexChanged
				}
				pane.fileFilter.searchOptions, pane.fileFilter.preparedSearch, pane.fileFilter.searchBase = options, query, cache.prepared
			}
			return nil
		}, err
	}, func(err error) {
		if extensionRevisionChanged(err) && cache.refreshPending {
			reschedule()
		} else if err != nil {
			cache.paused = true
			return
		}
		d.runFileFilterTask(id, open)
	})
}

func extensionRevisionChanged(err error) bool {
	return errors.Is(err, library.ErrExtensionIndexChanged) || errors.Is(err, plugins.ErrExtensionTypesChanged)
}

func (d *Desktop) preparedFileFilter(pane *browser) (*fileFilterOptions, *fileFilterAttempt, bool) {
	if d.paneSession(pane) == nil || d.providers == nil {
		return nil, nil, false
	}
	open := d.sessions[pane.workspaceID]
	cache := &open.fileFilters
	options := cache.prepared
	if options != nil && options.providerRevision != d.providers.Revision() {
		options = nil
	}
	query := strings.TrimSpace(pane.fileFilter.search)
	if pane.fileFilter.hasPreparedSearch(options, query) {
		options = pane.fileFilter.searchOptions
	}
	task := cache.attempt
	if cache.searchPane != nil && (cache.searchPane != pane || cache.searchQuery != query) {
		task = nil
	}
	return options, task, cache.indexRunning
}
