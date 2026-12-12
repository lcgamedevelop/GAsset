package thumbnails

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Artifact struct {
	Key       string         `json:"key"`
	Revision  string         `json:"preview_revision"`
	Unchanged bool           `json:"-"`
	Info      sdk.Inspection `json:"info"`
	validate  func(context.Context) error
	PNG       []byte `json:"-"`
}

// Validate checks that an asynchronous receipt still describes its authorized source.
func (a Artifact) Validate(ctx context.Context) error {
	if a.validate == nil {
		return nil
	}
	return a.validate(ctx)
}

type Phase string

const (
	Checking  Phase = "checking"
	Queued    Phase = "queued"
	Rendering Phase = "rendering"
	Syncing   Phase = "syncing"
)

var ErrCancelled = errors.New("thumbnail generation cancelled")
var ErrUnavailable = errPreviewUnavailable

type Access struct {
	// Binding includes the connection's grant, host startup and workspace.
	Binding string
	Owner   string
	Permit  func(root, relative string) bool
}

func (a Access) permits(root, relative string) bool {
	return a.Permit == nil || a.Permit(root, relative)
}

type Request struct {
	Bounds        int
	Visible       bool
	Delivery      bool
	KnownRevision string
	Access        Access
}

type diagramThumbnail struct {
	providerID, kind string
	locator          documents.DiagramLocator
}

type Service struct {
	context          context.Context
	providers        *plugins.Host
	renderer         *rendering.Renderer
	compilers        documents.Compilers
	stateDir         string
	now              func() time.Time
	commonMu         sync.RWMutex
	common           CommonSettings
	commonRevision   uint64
	commonError      error
	policyMu         sync.RWMutex
	policy           Policy
	policyError      error
	policyChanged    chan struct{}
	stopMaintenance  context.CancelFunc
	workspaces       map[string]*library.Session
	cacheGenerations map[string]uint64
	cacheLeases      map[string]map[string]int
	stores           map[string]*previewStore
	admission        chan struct{}
	renderSlots      chan struct{}
	ticketSlots      chan struct{}
	mu               sync.Mutex
	cacheMu          sync.Mutex
	stageMu          sync.Mutex
	stages           map[string]string
	jobs             map[string]*contentJob
	deliveries       map[string]*delivery
	workers          sync.WaitGroup
	closed           bool
}

func New(ctx context.Context, stateDir string, providers *plugins.Host, renderer *rendering.Renderer, compilers documents.Compilers) *Service {
	return newService(ctx, stateDir, providers, renderer, compilers, time.Now)
}

func newService(ctx context.Context, stateDir string, providers *plugins.Host, renderer *rendering.Renderer,
	compilers documents.Compilers, now func() time.Time) *Service {
	ctx, stopMaintenance := context.WithCancel(ctx)
	policy, policyError := loadPolicy(filepath.Join(stateDir, policyFileName))
	common, commonError := loadCommonSettings(stateDir)
	service := &Service{
		context: ctx, providers: providers, renderer: renderer, compilers: compilers, now: now,
		stateDir: stateDir, policy: policy, policyError: policyError, policyChanged: make(chan struct{}, 1),
		common: common, commonRevision: 1, commonError: commonError,
		stopMaintenance: stopMaintenance, workspaces: make(map[string]*library.Session),
		cacheGenerations: make(map[string]uint64), cacheLeases: make(map[string]map[string]int),
		stores: make(map[string]*previewStore), stages: make(map[string]string), admission: make(chan struct{}, 4), renderSlots: make(chan struct{}, 2), ticketSlots: make(chan struct{}, 64),
		jobs: make(map[string]*contentJob), deliveries: make(map[string]*delivery),
	}
	service.workers.Go(service.maintain)
	return service
}

type CoverStyle struct {
	Background string
	Palette    preferences.Palette
}

func (s *Service) Get(ctx context.Context, session *library.Session, entry library.Entry, bounds int) (Artifact, error) {
	return s.Preview(ctx, session, entry, Request{Bounds: bounds, Delivery: true}, nil)
}

func (s *Service) Preview(ctx context.Context, session *library.Session, entry library.Entry, request Request,
	update func(Phase)) (Artifact, error) {
	return s.get(ctx, session, entry, request, CoverStyle{}, nil, update)
}

func (s *Service) GetDocumentCover(ctx context.Context, session *library.Session, entry library.Entry,
	bounds int, style CoverStyle) (Artifact, error) {
	return s.PreviewCover(ctx, session, entry, Request{Bounds: bounds}, style, nil)
}

func (s *Service) PreviewCover(ctx context.Context, session *library.Session, entry library.Entry,
	request Request, style CoverStyle, update func(Phase)) (Artifact, error) {
	if style.Background == "" {
		style.Background = "#fff"
	}
	return s.get(ctx, session, entry, request, style, nil, update)
}

func (s *Service) GetDiagram(ctx context.Context, session *library.Session, entry library.Entry,
	providerID, kind string, locator documents.DiagramLocator, bounds int) (Artifact, error) {
	return s.PreviewDiagram(ctx, session, entry, providerID, kind, locator, Request{Bounds: bounds}, nil)
}

func (s *Service) PreviewDiagram(ctx context.Context, session *library.Session, entry library.Entry,
	providerID, kind string, locator documents.DiagramLocator, request Request, update func(Phase)) (Artifact, error) {
	if locator.BlockID == "" || locator.FileRevision == "" || locator.ResourceID != fmt.Sprint(entry.ID) {
		return Artifact{}, errors.New("expected an exact diagram block locator")
	}
	return s.get(ctx, session, entry, request, CoverStyle{}, &diagramThumbnail{providerID, kind, locator}, update)
}

func (s *Service) get(ctx context.Context, session *library.Session, entry library.Entry,
	request Request, style CoverStyle, diagram *diagramThumbnail, update func(Phase)) (Artifact, error) {
	start := time.Now()
	s.mu.Lock()
	if s.closed || s.context.Err() != nil {
		s.mu.Unlock()
		return Artifact{}, errors.New("thumbnail service is closing")
	}
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	end, err := session.BeginWork()
	if err != nil {
		return Artifact{}, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopSession := context.AfterFunc(session.Context, cancel)
	defer stopSession()
	stopHost := context.AfterFunc(s.context, cancel)
	defer stopHost()
	if update != nil {
		update(Checking)
	}
	ref, err := s.source(ctx, session, entry, request, style, diagram)
	if err != nil {
		return Artifact{}, err
	}
	if a, hit := s.cached(ctx, ref, request); hit {
		return a, nil
	}
	if request.Visible {
		timer := time.NewTimer(time.Until(start.Add(150 * time.Millisecond)))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return Artifact{}, ctx.Err()
		}
	}
	select {
	case s.admission <- struct{}{}:
		defer func() { <-s.admission }()
	case <-ctx.Done():
		return Artifact{}, ctx.Err()
	}
	if a, hit := s.cached(ctx, ref, request); hit {
		return a, nil
	}
	prepared, err := s.prepare(ctx, ref)
	if err != nil {
		return Artifact{}, err
	}
	info := prepared.alias.Info
	if prepared.content == "" {
		return Artifact{Info: info}, nil
	}
	pixels, err := s.awaitRender(ctx, ref, prepared, update)
	if err != nil {
		return Artifact{Info: info}, err
	}
	if err := s.verify(ctx, ref, prepared.alias.Markers); err != nil {
		return Artifact{Info: info}, err
	}
	meta := prepared.alias
	meta.Revision = previewRevision(ref, prepared.content, meta.Markers)
	// The live request can use valid bytes even if storage is full.
	_ = s.publishStored(ctx, generatedStore, session.Workspace.ID, ref.alias, prepared.content, meta, pixels, ref.epoch)
	return s.deliver(ctx, ref, meta, prepared.content, pixels, request)
}

func previewRevision(ref previewSource, content string, markers []sourceMarker) string {
	encoded, _ := json.Marshal(markers)
	return keyOf(ref.alias, content, fmt.Sprint(ref.epoch), string(encoded))
}

func (s *Service) cached(ctx context.Context, ref previewSource, request Request) (Artifact, bool) {
	content, meta, err := s.lookupStored(ctx, generatedStore, ref.alias)
	if err != nil || meta.Revision != previewRevision(ref, content, meta.Markers) ||
		s.verify(ctx, ref, meta.Markers) != nil {
		return Artifact{}, false
	}
	pixels, err := s.readStored(ctx, generatedStore, content, ref.alias, ref.bounds)
	if err != nil {
		return Artifact{}, false
	}
	result, err := s.deliver(ctx, ref, meta, content, pixels, request)
	return result, err == nil
}

func (s *Service) verify(ctx context.Context, ref previewSource, markers []sourceMarker) error {
	if !s.active(ref) {
		return errors.New("thumbnail request generation expired")
	}
	return ref.current(ctx, markers)
}

func (s *Service) active(ref previewSource) bool {
	if ref.session.Context.Err() != nil || ref.session.ProcessingGeneration() != ref.policy ||
		s.context.Err() != nil || ref.common != 0 && ref.common != s.CommonRevision() ||
		s.CacheRevision(ref.session.Workspace.ID) != ref.epoch {
		return false
	}
	pkg, ok := s.providers.Find(ref.owner.ProviderID)
	return ok && pkg.Generation == ref.owner.Generation && s.providers.ScopeAvailable(ref.owner.Scope)
}

func (s *Service) CacheRevision(workspace string) uint64 {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	return s.cacheGenerations[workspace]
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(buf []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}

func (s *Service) render(ctx context.Context, ref previewSource, source preparedPreview) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source.action != "" {
		return s.renderWorker(ctx, ref, source)
	}
	switch source.kind {
	case "image":
		return media.ThumbnailWithin(source.data, ref.bounds, ref.pixels)
	case "svg", "mermaid":
		return s.renderer.Render(ctx, rendering.Source{
			Kind: source.kind, Body: string(source.data), CoverBackground: ref.cover.Background,
		}, ref.bounds)
	default:
		return nil, ErrUnavailable
	}
}

func (s *Service) renderWorker(ctx context.Context, ref previewSource, source preparedPreview) ([]byte, error) {
	slot, cleanup, err := s.openStage(ref.session.Workspace.ID)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	const input, output = "source", "preview.png"
	if err := slot.WriteFile(input, source.data, 0o600); err != nil {
		return nil, err
	}
	inputs := []sdk.StagedThumbnailInput{{Role: "source", Path: filepath.Join(slot.Name(), input)}}
	for i, dependency := range source.extra {
		name := fmt.Sprintf("dependency-%d", i)
		if err := slot.WriteFile(name, dependency.data, 0o600); err != nil {
			return nil, err
		}
		inputs = append(inputs, sdk.StagedThumbnailInput{Role: dependency.role, Path: filepath.Join(slot.Name(), name)})
	}

	file, err := slot.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	before, err := file.Stat()
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	var result sdk.ThumbnailResult
	err = s.providers.CallOwned(ctx, ref.owner, source.action, sdk.ThumbnailRequest{
		Input: inputs[0].Path, Inputs: inputs, Output: filepath.Join(slot.Name(), output),
		Type: ref.kind.ID, Format: ref.decoderFormat(), Bounds: ref.bounds, MaxPixels: ref.pixels,
	}, &result, false)
	if err != nil {
		return nil, err
	}
	after, err := slot.Lstat(output)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) ||
		result.Bytes != after.Size() || result.Bytes > sdk.ThumbnailOutputLimit {
		return nil, errors.New("preview provider changed the staged slot or exceeded its budget")
	}
	return readPNGFile(slot, output, ref.bounds)
}

func (s *Service) Close() {
	s.stopMaintenance()
	s.mu.Lock()
	s.closed = true
	for _, job := range s.jobs {
		job.cancel()
	}
	for key := range s.deliveries {
		s.dropDelivery(key)
	}
	s.mu.Unlock()
	s.workers.Wait()
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	for space, store := range s.stores {
		_ = store.db.Close()
		delete(s.stores, space)
	}
}

// TakeTicket reserves an asynchronous request until its caller releases it.
func (s *Service) TakeTicket() (func(), bool) {
	select {
	case s.ticketSlots <- struct{}{}:
		return sync.OnceFunc(func() { <-s.ticketSlots }), true
	default:
		return nil, false
	}
}
