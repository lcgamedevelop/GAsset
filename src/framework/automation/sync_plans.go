package automation

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type syncPlanService struct {
	*syncPlanStore
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	jobs    map[string]context.CancelCauseFunc
	workers sync.WaitGroup
}

type syncPlanHandle struct {
	ID string `json:"plan_id"`
}

type SyncPlanPageRequest struct {
	ID         string `json:"plan_id"`
	Cursor     string `json:"cursor,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Comparison string `json:"comparison,omitempty"`
}

type SyncPlanRunRequest struct {
	ID       string `json:"plan_id"`
	KeepBoth *bool  `json:"keep_both,omitempty"`
}

type syncEndpoints struct {
	from, to       *library.Session
	source, target library.ImportTarget
}

var errSyncPause = errors.New("sync_paused")
var errSyncCancel = errors.New("sync_canceled")
var errSyncEntryLimit = errors.New("sync_entry_limit")

func newSyncPlanService(ctx context.Context, store *syncPlanStore) *syncPlanService {
	run, cancel := context.WithCancel(ctx)
	return &syncPlanService{syncPlanStore: store, ctx: run, cancel: cancel, jobs: make(map[string]context.CancelCauseFunc)}
}

func (s *syncPlanService) reserve(id string) (context.Context, context.CancelCauseFunc, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	if s.jobs[id] != nil || len(s.jobs) >= 2 {
		return nil, nil, nil, errors.New("resource_exhausted")
	}
	ctx, cancel := context.WithCancelCause(s.ctx)
	s.jobs[id] = cancel
	s.workers.Add(1)
	return ctx, cancel, func() {
		cancel(context.Canceled)
		s.mu.Lock()
		delete(s.jobs, id)
		s.mu.Unlock()
		s.workers.Done()
	}, nil
}

func (s *syncPlanService) stop(id string, cause error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.jobs[id]; cancel != nil {
		cancel(cause)
		return true
	}
	return false
}

func (s *syncPlanService) close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.workers.Wait()
	_ = s.db.Close()
}

func (h *hostRoutes) registerSyncPlans(commands *mcp.Server) {
	s := h.syncPlans
	if s == nil {
		return
	}
	remoteTool(commands, h.identity, false, "gasset.framework.sync.plan",
		"Start a read-only directory comparison between two mounted locations on this host.", h.startSyncPlan)
	remoteTool(commands, h.identity, false, "gasset.framework.sync.list",
		"List the authorized account's recent synchronization plans.",
		func(ctx context.Context, _ struct{}) ([]SyncPlanStatus, error) {
			rows, err := s.db.Query(ctx, "SELECT id FROM sync_plans WHERE owner=? ORDER BY touched DESC,id DESC LIMIT 8", h.identity.account)
			if err != nil {
				return nil, err
			}
			plans := make([]SyncPlanStatus, 0, len(rows.Values))
			for _, row := range rows.Values {
				plan, err := h.authorizedSyncPlan(ctx, row[0].(string))
				if err == nil {
					plans = append(plans, SyncPlanStatus{ID: plan.ID, State: plan.state, Endpoints: plan.Endpoints,
						Scanned: plan.scanned, Problem: plan.problem, ReusedDigests: plan.reused})
				}
			}
			return plans, nil
		})
	remoteTool(commands, h.identity, false, "gasset.framework.sync.status",
		"Read the state, scan progress, and outcomes of a synchronization plan.",
		func(ctx context.Context, request syncPlanHandle) (SyncPlanStatus, error) {
			plan, err := h.authorizedSyncPlan(ctx, request.ID)
			if err != nil {
				return SyncPlanStatus{}, err
			}
			return s.status(ctx, plan)
		})
	remoteTool(commands, h.identity, false, "gasset.framework.sync.plan_page",
		"Read a stable page of a sealed comparison and any recorded file receipts.", h.syncPlanPage)
	remoteTool(commands, h.identity, false, "gasset.framework.sync.cancel", "Cancel pending synchronization work and retain its receipts.",
		func(ctx context.Context, request syncPlanHandle) (map[string]bool, error) {
			plan, err := h.authorizedSyncPlan(ctx, request.ID)
			if err != nil {
				return nil, err
			}
			result, err := s.db.Execute(ctx, `UPDATE sync_plans SET state='canceled',problem='',touched=?
				WHERE id=? AND state IN ('comparing','ready','paused','running')`, time.Now().Unix(), plan.ID)
			if err != nil {
				return nil, err
			}
			if result.Changes == 1 {
				s.stop(plan.ID, errSyncCancel)
			}
			return map[string]bool{"canceled": plan.state == "canceled" || result.Changes == 1}, nil
		})
	if h.writes && h.files != nil {
		remoteTool(commands, h.identity, false, "gasset.framework.sync.run",
			"Apply a sealed plan or resume its unfinished work. Destination-only files are retained.", h.startSyncRun)
		remoteTool(commands, h.identity, false, "gasset.framework.sync.pause", "Stop a running plan at its recorded file checkpoints.",
			func(ctx context.Context, request syncPlanHandle) (map[string]bool, error) {
				plan, err := h.authorizedSyncPlan(ctx, request.ID)
				if err != nil {
					return nil, err
				}
				return map[string]bool{"paused": plan.state == "paused" || plan.state == "running" && s.stop(plan.ID, errSyncPause)}, nil
			})
	}
}

func (h *hostRoutes) authorizedSyncPlan(ctx context.Context, id string) (syncStoredPlan, error) {
	if !validSyncPlanID(id) {
		return syncStoredPlan{}, errSyncPlanMissing
	}
	plan, err := h.syncPlans.get(ctx, id, h.identity.account)
	if err != nil {
		return syncStoredPlan{}, err
	}
	if plan.Server != h.identity.server || !h.allowed(plan.Endpoints.Source.WorkspaceID) ||
		!h.allowed(plan.Endpoints.Destination.WorkspaceID) {
		return syncStoredPlan{}, errors.New("permission_denied")
	}
	if plan.Grant != h.identity.grantRevision() {
		return syncStoredPlan{}, library.ErrSourceRevision
	}
	return plan, nil
}

func validSyncPlanID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, char := range id {
		if !(char >= 'A' && char <= 'Z' || char >= '2' && char <= '7') {
			return false
		}
	}
	return true
}

func (h *hostRoutes) syncPlanPage(ctx context.Context, request SyncPlanPageRequest) (SyncPlanPage, error) {
	plan, err := h.authorizedSyncPlan(ctx, request.ID)
	if err != nil {
		return SyncPlanPage{}, err
	}
	switch plan.state {
	case "ready", "paused", "running", "complete", "canceled":
	default:
		return SyncPlanPage{}, errors.New("invalid_state")
	}
	switch request.Comparison {
	case "", "new", "updated", "identical", "conflict", "case_conflict", "destination_only", "unknown":
	default:
		return SyncPlanPage{}, errors.New("invalid_request")
	}
	if request.Limit == 0 {
		request.Limit = defaultSyncPageSize
	}
	if request.Limit < 1 || request.Limit > maximumSyncPageSize {
		return SyncPlanPage{}, errors.New("invalid_request")
	}
	after, err := syncPageStart(request.ID, request.Cursor)
	if err != nil {
		return SyncPlanPage{}, err
	}
	items, err := h.syncPlans.items(ctx, plan.ID, after, request.Comparison, request.Limit+1)
	if err != nil {
		return SyncPlanPage{}, err
	}
	result := SyncPlanPage{Items: make([]SyncPlanItem, 0, min(len(items), request.Limit))}
	for _, item := range items[:min(len(items), request.Limit)] {
		result.Items = append(result.Items, item.SyncPlanItem)
	}
	if len(items) > request.Limit {
		result.NextCursor = syncPageCursor(plan.ID, result.Items[len(result.Items)-1].Path)
	}
	return result, nil
}

func (h *hostRoutes) syncLocations(ctx context.Context, req SyncPlanRequest, reopen bool) (syncEndpoints, context.Context, func(), error) {
	from, to, run, finish, err := h.bindFolders(ctx, req.Source, req.Destination, reopen)
	if err != nil {
		return syncEndpoints{}, nil, nil, err
	}
	source, err := from.CaptureTransferTarget(run, req.Source.RootID, req.Source.Directory)
	if err != nil {
		finish()
		return syncEndpoints{}, nil, nil, err
	}
	target, err := to.CaptureTransferTarget(run, req.Destination.RootID, req.Destination.Directory)
	if err != nil {
		finish()
		return syncEndpoints{}, nil, nil, err
	}
	return syncEndpoints{from, to, source, target}, run, finish, nil
}

func (h *hostRoutes) startSyncPlan(ctx context.Context, request SyncPlanRequest) (SyncPlanStatus, error) {
	s := h.syncPlans
	id := rand.Text()
	task, stop, cleanup, err := s.reserve(id)
	if err != nil {
		return SyncPlanStatus{}, err
	}
	locations, run, finish, err := h.syncLocations(task, request, false)
	if err != nil {
		cleanup()
		return SyncPlanStatus{}, err
	}
	plan, err := h.describeSyncPlan(run, id, request, locations)
	if err == nil {
		err = s.add(ctx, plan)
	}
	if err != nil {
		finish()
		cleanup()
		return SyncPlanStatus{}, err
	}
	live := h.tasks.Start(tasks.Spec{
		Scope: locations.to.TaskScope(), Target: request.Destination.Directory,
		Owner: h.identity.taskOwner(), SourceWorkspace: request.Source.WorkspaceID,
		Kind: "sync.compare", Phase: "comparing", Unit: "items",
	}, func() { stop(errSyncCancel) })
	go func() {
		defer live.Finish()
		defer cleanup()
		defer finish()
		run = library.WithTransferPolicy(run, plan.Policy)
		err := h.buildSyncPlan(run, plan, locations, live)
		if err != nil {
			state, problem := "failed", transferFailureCode(err)
			if errors.Is(context.Cause(task), errSyncCancel) {
				state, problem = "canceled", ""
			} else if errors.Is(err, errSyncEntryLimit) {
				problem = "comparison_entry_limit"
			}
			save, cancel := context.WithTimeout(context.WithoutCancel(run), 5*time.Second)
			defer cancel()
			_ = s.state(save, id, state, problem)
		}
	}()
	return SyncPlanStatus{ID: id, Endpoints: request, State: "comparing"}, nil
}

func (h *hostRoutes) describeSyncPlan(ctx context.Context, id string, endpoints SyncPlanRequest, locations syncEndpoints) (syncPlanRecord, error) {
	from, err := locations.source.StableIdentity()
	if err != nil {
		return syncPlanRecord{}, err
	}
	to, err := locations.target.StableIdentity()
	if err != nil {
		return syncPlanRecord{}, err
	}
	build := func(parent, child string) bool {
		relative, err := filepath.Rel(parent, child)
		return err == nil && filepath.IsLocal(relative)
	}
	if from == to || build(locations.source.Path(), locations.target.Path()) || build(locations.target.Path(), locations.source.Path()) {
		return syncPlanRecord{}, errors.New("the two comparison locations overlap")
	}
	fromRules, err := locations.from.SyncRules(ctx)
	if err != nil {
		return syncPlanRecord{}, err
	}
	toRules, err := locations.to.SyncRules(ctx)
	if err != nil {
		return syncPlanRecord{}, err
	}
	scopeData, _ := json.Marshal([]string{h.identity.server, h.identity.account, h.identity.grantRevision(),
		endpoints.Source.WorkspaceID, endpoints.Source.RootID, endpoints.Source.Directory, from, fromRules,
		endpoints.Destination.WorkspaceID, endpoints.Destination.RootID, endpoints.Destination.Directory, to, toRules})
	scope := sha256.Sum256(scopeData)
	return syncPlanRecord{ID: id, Endpoints: endpoints, Server: h.identity.server, Account: h.identity.account,
		Grant: h.identity.grantRevision(), FromID: from, ToID: to, FromRules: fromRules, ToRules: toRules,
		Scope: hex.EncodeToString(scope[:]), Policy: h.options.Remote.transferSettings.policy()}, nil
}

func (h *hostRoutes) buildSyncPlan(ctx context.Context, plan syncPlanRecord, locations syncEndpoints, task *tasks.Task) error {
	s := h.syncPlans
	previous, err := s.priorPlan(ctx, plan.Scope, plan.ID)
	if err != nil {
		return err
	}
	count := 0
	for side, endpoint := range []struct {
		folder  WorkspaceFolder
		session *library.Session
		target  library.ImportTarget
	}{{plan.Endpoints.Source, locations.from, locations.source}, {plan.Endpoints.Destination, locations.to, locations.target}} {
		batch := make([]library.SyncObservation, 0, 512)
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			err := s.observations(ctx, plan.ID, side, batch)
			batch = batch[:0]
			return err
		}
		allowed := func(relative string) bool {
			return permitsRemotePath(endpoint.session.Workspace, h.options.Remote.StateDirectory, endpoint.folder.RootID, relative)
		}
		var cached func(string, string) (string, error)
		if previous != "" {
			cached = func(relative, stamp string) (string, error) {
				return s.digest(ctx, previous, side, relative, stamp)
			}
		}
		err := endpoint.target.WalkSyncFolder(ctx, allowed, cached, func(entry library.SyncObservation) error {
			if count >= plan.Policy.ComparisonMaxEntries {
				return errSyncEntryLimit
			}
			count++
			if count%64 == 0 {
				task.Update("comparing", int64(count), 0)
			}
			batch = append(batch, entry)
			if len(batch) == cap(batch) {
				return flush()
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
	}
	task.Update("comparing", int64(count), 0)
	current, err := h.describeSyncPlan(ctx, plan.ID, plan.Endpoints, locations)
	if err != nil {
		return err
	}
	if current.Scope != plan.Scope {
		return library.ErrSourceRevision
	}
	return s.seal(ctx, plan)
}

func (h *hostRoutes) startSyncRun(ctx context.Context, request SyncPlanRunRequest) (SyncPlanStatus, error) {
	s := h.syncPlans
	plan, err := h.authorizedSyncPlan(ctx, request.ID)
	if err != nil {
		return SyncPlanStatus{}, err
	}
	if plan.state == "running" || plan.state == "complete" {
		return s.status(ctx, plan)
	}
	if plan.state != "ready" && plan.state != "paused" {
		return SyncPlanStatus{}, errors.New("invalid_state")
	}
	if request.KeepBoth != nil {
		if plan.state == "paused" && plan.keepBoth != *request.KeepBoth {
			return SyncPlanStatus{}, library.ErrCommandConflict
		}
		plan.keepBoth = *request.KeepBoth
	}
	task, stop, cleanup, err := s.reserve(plan.ID)
	if err != nil {
		return SyncPlanStatus{}, err
	}
	locations, run, finish, err := h.syncLocations(task, plan.Endpoints, true)
	if err == nil {
		current, scopeErr := h.describeSyncPlan(run, plan.ID, plan.Endpoints, locations)
		err = scopeErr
		if err == nil && current.Scope != plan.Scope {
			err = library.ErrSourceRevision
		}
	}
	if err == nil {
		result, updateErr := s.db.Execute(ctx, "UPDATE sync_plans SET state='running',problem='',keep_both=? WHERE id=? AND state IN ('ready','paused')", plan.keepBoth, plan.ID)
		err = updateErr
		if err == nil && result.Changes != 1 {
			err = errors.New("invalid_state")
		}
	}
	if err != nil {
		if finish != nil {
			finish()
		}
		cleanup()
		return SyncPlanStatus{}, err
	}
	live := h.tasks.Start(tasks.Spec{
		Scope: locations.to.TaskScope(), Target: plan.Endpoints.Destination.Directory,
		Owner: h.identity.taskOwner(), SourceWorkspace: plan.Endpoints.Source.WorkspaceID,
		Kind: "sync.apply", Phase: "synchronizing", Unit: "items", Control: "pause",
	}, func() { stop(errSyncPause) })
	go func() {
		defer live.Finish()
		defer cleanup()
		defer finish()
		run = library.WithTransferPolicy(run, plan.Policy)
		err := h.runSyncPlan(tasks.Within(run, live), plan, locations, live)
		state, problem := "complete", ""
		if err != nil {
			state, problem = "paused", transferFailureCode(err)
		}
		if errors.Is(context.Cause(task), errSyncCancel) {
			state, problem = "canceled", ""
		} else if errors.Is(context.Cause(task), errSyncPause) {
			state, problem = "paused", ""
		}
		save, cancel := context.WithTimeout(context.WithoutCancel(run), 5*time.Second)
		defer cancel()
		_ = s.state(save, plan.ID, state, problem)
	}()
	plan.state = "running"
	return SyncPlanStatus{ID: plan.ID, Endpoints: plan.Endpoints, State: plan.state}, nil
}

func (h *hostRoutes) runSyncPlan(ctx context.Context, plan syncStoredPlan, locations syncEndpoints, task *tasks.Task) error {
	s := h.syncPlans
	defer locations.to.Refresh()
	total, err := s.eligibleSyncCount(ctx, plan.ID, plan.keepBoth)
	if err != nil {
		return err
	}
	var done int64
	task.Update("synchronizing", done, total)
	after := ""
	for {
		items, err := s.items(ctx, plan.ID, after, "eligible", defaultSyncPageSize)
		if err != nil || len(items) == 0 {
			return err
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			after = item.Path
			if item.State == "conflict" && (!plan.keepBoth || item.Kind != "file") {
				continue
			}
			if item.Outcome != "running" {
				if err := s.outcome(ctx, plan.syncPlanRecord, item, "running", "", "", library.Receipt{}, false); err != nil {
					return err
				}
			}
			receipt, verified, opErr := h.publishSyncItem(ctx, plan, locations, item)
			record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			outcome, problem := "committed", ""
			if verified {
				outcome = "verified"
			} else if opErr != nil {
				outcome, problem = "failed", transferFailureCode(opErr)
				if receipt.Path != "" {
					outcome = "verification_pending"
				} else if ctx.Err() != nil {
					outcome, problem = "running", ""
				}
			}
			advance := item.Kind == "file" && item.State != "conflict" && (verified || opErr == nil)
			err := s.outcome(record, plan.syncPlanRecord, item, outcome, problem, receipt.DirectoryIdentity, receipt, advance)
			cancel()
			if err != nil {
				return err
			}
			done++
			task.Update("synchronizing", done, total)
		}
	}
}

func (h *hostRoutes) publishSyncItem(ctx context.Context, plan syncStoredPlan, locations syncEndpoints, item syncStoredItem) (library.Receipt, bool, error) {
	source, destination := plan.Endpoints.Source, plan.Endpoints.Destination
	sourcePath := path.Join(source.Directory, item.Path)
	destPath := path.Join(destination.Directory, item.Path)
	directory := item.Kind == "directory"
	state := h.options.Remote.StateDirectory
	if !permitsRemotePath(locations.from.Workspace, state, source.RootID, sourcePath) ||
		!permitsRemotePath(locations.to.Workspace, state, destination.RootID, destPath) {
		return library.Receipt{}, false, errors.New("permission_denied")
	}
	for _, location := range []struct {
		session  *library.Session
		root     string
		relative string
	}{{locations.from, source.RootID, sourcePath}, {locations.to, destination.RootID, destPath}} {
		ignored, err := location.session.IsIgnored(ctx, location.root, location.relative, directory)
		if err != nil || ignored {
			return library.Receipt{}, false, errors.Join(library.ErrSourceRevision, err)
		}
	}
	keyDigest := sha256.Sum256([]byte(plan.ID + "\x00" + item.Path))
	key := hex.EncodeToString(keyDigest[:])
	if item.Outcome == "running" {
		lookup := h.files.PublicationReceipt
		if item.State == "updated" {
			lookup = h.files.TransferReplacementReceipt
		}
		if receipt, found, err := lookup(ctx, locations.to, key); found || err != nil {
			return receipt, false, err
		}
	}
	pinnedSource, err := locations.from.CaptureMountedSelection(ctx, source.RootID, sourcePath)
	if err != nil {
		return library.Receipt{}, false, errors.Join(library.ErrSourceRevision, err)
	}
	sourceID, err := pinnedSource.StableIdentity()
	if err != nil || sourceID != item.sourceID {
		return library.Receipt{}, false, library.ErrSourceRevision
	}
	parent := path.Join(destination.Directory, item.parent)
	target, err := locations.to.CaptureTransferTarget(ctx, destination.RootID, parent)
	if err != nil {
		return library.Receipt{}, false, errors.Join(library.ErrSourceRevision, err)
	}
	expectedParent := item.parentID
	if expectedParent == "" && item.parent != "" {
		expectedParent, err = h.syncPlans.appliedDirectory(ctx, plan.ID, item.parent)
		if err != nil {
			return library.Receipt{}, false, err
		}
	}
	targetID, err := target.StableIdentity()
	if err != nil || expectedParent == "" || targetID != expectedParent {
		return library.Receipt{}, false, library.ErrSourceRevision
	}
	if item.Outcome == "running" && !directory && item.State != "conflict" {
		current, err := locations.to.FingerprintTransferTarget(ctx, destination.RootID, parent, path.Base(item.Path), nil)
		if err == nil && current.Exists && !current.Directory && current.SHA256 == item.source {
			return library.Receipt{}, true, nil
		}
	}
	if item.destinationID != "" && item.State != "new" {
		current, err := locations.to.CaptureMountedSelection(ctx, destination.RootID, destPath)
		if err != nil {
			return library.Receipt{}, false, errors.Join(library.ErrSourceRevision, err)
		}
		identity, err := current.StableIdentity()
		if err != nil || identity != item.destinationID {
			return library.Receipt{}, false, library.ErrSourceRevision
		}
	}
	switch {
	case directory && item.State == "new":
		root, _ := mountedRoot(locations.to.Workspace, destination.RootID)
		result, err := h.files.Execute(ctx, library.FileRequest{Action: library.NewFolder, Session: locations.to,
			DestinationRoot: root, Directory: parent, Name: path.Base(item.Path), DirectoryIdentity: expectedParent, RequestKey: key})
		return result, false, err
	case item.State == "updated":
		result, err := h.files.ReplaceTransfer(ctx, pinnedSource, target, item.destination, item.source, key)
		return result, false, err
	default:
		result, err := h.files.ImportVerified(ctx, pinnedSource, target, item.State == "conflict", item.source, key)
		return result, false, err
	}
}
