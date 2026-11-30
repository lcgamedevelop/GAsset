package library

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type Session struct {
	Workspace      Workspace
	Catalog        *Catalog
	Context        context.Context
	Generation     string
	cancel         context.CancelFunc
	refresh        chan struct{}
	pendingMu      sync.Mutex
	pending        map[Root]map[string]bool
	workers        sync.WaitGroup
	workMu         sync.Mutex
	closeOnce      sync.Once
	closeErr       error
	statusMu       sync.Mutex
	status         ScanStatus
	changed        func(ScanStatus)
	globalIgnores  func() GlobalIgnores
	classify       Classifier
	ignoreRevision atomic.Uint64
	browseLinks    browseLinkCache
	sourceMu       sync.Mutex
	sourceChanges  map[*sourceChangeSubscription]struct{}
	catalogChanges map[*catalogChangeSubscription]struct{}
}

type ScanStatus struct {
	Running bool
	Err     error
}

func OpenSession(parent context.Context, stateDir string, workspace Workspace,
	classify Classifier, changed func(ScanStatus)) (*Session, error) {
	return OpenSessionWithIgnores(parent, stateDir, workspace, classify, changed, DefaultGlobalIgnores)
}

func OpenSessionWithIgnores(parent context.Context, stateDir string, workspace Workspace,
	classify Classifier, changed func(ScanStatus), global func() GlobalIgnores) (*Session, error) {
	path, err := CatalogPath(stateDir, workspace)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	catalog, err := OpenCatalog(ctx, path)
	if err != nil {
		cancel()
		return nil, err
	}
	if err := catalog.configureMounts(ctx, workspace.Roots); err != nil {
		cancel()
		return nil, errors.Join(err, catalog.Close())
	}
	if len(workspace.Roots) == 0 {
		return &Session{Workspace: workspace, Catalog: catalog, Context: ctx,
			Generation: rand.Text(), cancel: cancel, globalIgnores: global, classify: classify}, nil
	}
	session := &Session{
		Workspace: workspace, Catalog: catalog, Context: ctx,
		Generation: rand.Text(),
		status:     ScanStatus{Running: true}, changed: changed,
		cancel: cancel, refresh: make(chan struct{}, 1), pending: make(map[Root]map[string]bool),
		globalIgnores: global, classify: classify,
	}
	session.workers.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-session.refresh:
				scans := session.takeScans()
				var total int64
				for _, directories := range scans {
					total += int64(len(directories))
				}
				if total == 0 {
					continue
				}
				task := session.StartTask(ctx, tasks.Spec{Kind: "resource.scan", Phase: "indexing", Unit: "items"}, nil)
				task.Update("indexing", 0, total)
				var scanned int64
				session.setStatus(ScanStatus{Running: true})
				var scanErr error
				var batch CatalogChangeBatch
				tracked := session.tracksCatalogChanges()
				for root, directories := range scans {
					for directory, revalidate := range directories {
						ignoreRevision := session.ignoreRevision.Load()
						globalRules := global()
						rules, err := session.WorkspaceIgnores(ctx)
						var changes CatalogChangeBatch
						var output *CatalogChangeBatch
						if tracked {
							output = &changes
						}
						if err == nil {
							err = catalog.scan(ctx, root, directory, classify, globalRules, rules, func() bool {
								return ignoreRevision == session.ignoreRevision.Load() && globalRules.Revision == global().Revision
							}, output)
						}
						if errors.Is(err, errScanSuperseded) {
							session.queueScans(root, []string{directory}, false, revalidate)
						} else {
							scope := MountedPathKey{RootID: root.ID, Relative: directory}
							switch {
							case err != nil:
								if len(changes.FailedScopes) == 0 {
									changes.FailedScopes = append(changes.FailedScopes, scope)
								}
							case revalidate || !tracked:
								changes.RecoveryScopes = append(changes.RecoveryScopes, scope)
							default:
								changes.LiveScopes = append(changes.LiveScopes, scope)
							}
							batch.Merge(changes)
							scanErr = errors.Join(scanErr, err)
						}
						scanned++
						task.Update("indexing", scanned, total)
					}
				}
				if ctx.Err() == nil {
					if !batch.Empty() && batch.Revision == 0 && session.tracksCatalogChanges() {
						batch.Revision, _ = catalog.Revision(ctx)
					}
					session.publishCatalogChanges(batch)
					session.pendingMu.Lock()
					session.setStatus(ScanStatus{Running: len(session.pending) > 0, Err: scanErr})
					session.pendingMu.Unlock()
				}
				task.Finish()
			}
		}
	})
	for _, root := range workspace.Roots {
		session.workers.Go(func() { session.watch(ctx, root) })
	}
	session.Refresh()
	return session, nil
}

func (s *Session) Refresh() {
	s.browseLinks.reset()
	s.schedule(func() {
		for _, root := range s.Workspace.Roots {
			s.requestScan(root, ".")
		}
	})
}

func (s *Session) CalculateFolder(rootID, directory string) {
	for _, root := range s.Workspace.Roots {
		if root.ID == rootID {
			s.schedule(func() { s.requestScan(root, directory) })
			return
		}
	}
}

func (s *Session) schedule(work func()) {
	end, err := s.BeginWork()
	if err != nil {
		return
	}
	go func() {
		defer end()
		work()
	}()
}

func (s *Session) Status() ScanStatus {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	return s.status
}

func (s *Session) setStatus(status ScanStatus) {
	s.statusMu.Lock()
	s.status = status
	s.statusMu.Unlock()
	if s.changed != nil {
		s.changed(status)
	}
}

func (s *Session) BeginWork() (func(), error) {
	s.workMu.Lock()
	defer s.workMu.Unlock()
	if err := s.Context.Err(); err != nil {
		return nil, err
	}
	s.workers.Add(1)
	return s.workers.Done, nil
}

func (s *Session) requestScan(root Root, directory string) {
	s.queueScan(root, directory, true)
}

func (s *Session) queueScan(root Root, directory string, invalidate bool) {
	s.queueScans(root, []string{directory}, invalidate, true)
}

func (s *Session) queueWatchBatch(root Root, events []mygo.FileEvent) {
	directories := make([]string, 0, len(events))
	for _, event := range events {
		directories = append(directories, event.Path)
	}
	s.queueScans(root, directories, true, false)
}

func (s *Session) queueScans(root Root, paths []string, invalidate, revalidate bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	queued := false
	var scanErr error
	for _, relative := range paths {
		directory := path.Clean(relative)
		if !filepath.IsLocal(filepath.FromSlash(directory)) {
			continue
		}
		if invalidate {
			s.browseLinks.invalidate(MountedPathKey{RootID: root.ID, Relative: directory})
			if err := s.Catalog.Invalidate(s.Context, root.ID, directory); err != nil {
				scanErr = errors.Join(scanErr, err)
				continue
			}
		}
		s.addPendingScan(root, directory, revalidate)
		queued = true
	}
	if s.Context.Err() != nil || !queued && scanErr == nil {
		return
	}
	s.setStatus(ScanStatus{Running: len(s.pending) > 0, Err: scanErr})
	if queued {
		select {
		case s.refresh <- struct{}{}:
		default:
		}
	}
}

func (s *Session) addPendingScan(root Root, directory string, revalidate bool) {
	directories := s.pending[root]
	if directories == nil {
		directories = make(map[string]bool)
		s.pending[root] = directories
	}
	if len(directories) >= 64 {
		directory, revalidate = ".", true
	}
	if directory == "." {
		for _, recovery := range directories {
			revalidate = revalidate || recovery
		}
		clear(directories)
	}
	for existing, recovery := range directories {
		if existing == "." || existing == directory || strings.HasPrefix(directory, existing+"/") {
			directories[existing] = recovery || revalidate
			return
		}
		if strings.HasPrefix(existing, directory+"/") {
			revalidate = revalidate || recovery
			delete(directories, existing)
		}
	}
	directories[directory] = revalidate
}

func (s *Session) takeScans() map[Root]map[string]bool {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	pending := s.pending
	s.pending = make(map[Root]map[string]bool)
	return pending
}

func (s *Session) watch(ctx context.Context, root Root) {
	for ctx.Err() == nil {
		watcher, err := mygo.WatchFiles(ctx, root.Path, mygo.FileWatchOptions{
			Recursive: true, HintsOnly: true,
			Ignore: func(relative string, directory bool) bool {
				return hardIgnored(path.Base(relative))
			},
		})
		if err == nil {
			s.notifySourceChanges(root.ID, []mygo.FileEvent{{Path: "."}})
			s.requestScan(root, ".")
			for ctx.Err() == nil {
				events, err := watcher.Next(ctx)
				if err != nil {
					if errors.Is(err, io.EOF) {
						s.notifySourceChanges(root.ID, []mygo.FileEvent{{Path: "."}})
						s.requestScan(root, ".")
					}
					break
				}
				s.notifySourceChanges(root.ID, events)
				s.queueWatchBatch(root, events)
			}
			_ = watcher.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.StopAdmission()
		s.workers.Wait()
		s.closeErr = s.Catalog.Close()
	})
	return s.closeErr
}

func (s *Session) StopAdmission() {
	s.workMu.Lock()
	defer s.workMu.Unlock()
	s.cancel()
	s.sourceMu.Lock()
	clear(s.sourceChanges)
	clear(s.catalogChanges)
	s.sourceMu.Unlock()
}

func (s *Session) Scope() string {
	return s.Workspace.ID + ":" + s.Generation
}
