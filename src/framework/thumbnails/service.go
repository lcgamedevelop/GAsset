package thumbnails

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Artifact struct {
	Key  string         `json:"key"`
	Info sdk.Inspection `json:"info"`
	PNG  []byte         `json:"-"`
}

type flight struct {
	owner            sdk.OwnerRef
	artifact         Artifact
	err              error
	done             chan struct{}
	cancel           context.CancelFunc
	users            int
	session          *library.Session
	entry            library.Entry
	root             library.Root
	relative         string
	sourceLimit      int64
	commonRevision   uint64
	policyGeneration uint64
	sourceHash       [sha256.Size]byte
	diagram          *diagramThumbnail
	dependencies     []documents.Dependency
	coverBackground  string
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
	admission        chan struct{}
	mu               sync.Mutex
	cacheMu          sync.Mutex
	flights          map[string]*flight
	order            []string
	artifacts        map[string]*flight
	workers          sync.WaitGroup
	closed           bool
}

func New(ctx context.Context, stateDir string, providers *plugins.Host, renderer *rendering.Renderer, compilers documents.Compilers) *Service {
	ctx, stopMaintenance := context.WithCancel(ctx)
	policy, policyError := loadPolicy(filepath.Join(stateDir, policyFileName))
	common, commonError := loadCommonSettings(stateDir)
	service := &Service{
		context: ctx, providers: providers, renderer: renderer, compilers: compilers,
		stateDir: stateDir, policy: policy, policyError: policyError, policyChanged: make(chan struct{}, 1),
		common: common, commonRevision: 1, commonError: commonError,
		stopMaintenance: stopMaintenance, workspaces: make(map[string]*library.Session),
		cacheGenerations: make(map[string]uint64), cacheLeases: make(map[string]map[string]int),
		admission: make(chan struct{}, 2), flights: make(map[string]*flight), artifacts: make(map[string]*flight),
	}
	service.workers.Add(1)
	go service.maintain()
	return service
}

func (s *Service) Get(ctx context.Context, session *library.Session, entry library.Entry, bounds int) (Artifact, error) {
	return s.get(ctx, session, entry, bounds, CoverStyle{}, nil)
}

type CoverStyle struct {
	Background string
	Palette    preferences.Palette
}

// GetDocumentCover renders a vector cover at its intrinsic aspect ratio.
func (s *Service) GetDocumentCover(ctx context.Context, session *library.Session, entry library.Entry,
	bounds int, style CoverStyle) (Artifact, error) {
	if style.Background == "" {
		style.Background = "#fff"
	}
	return s.get(ctx, session, entry, bounds, style, nil)
}

// GetDiagram renders an exact source block from the workspace. The provider's visual
// recipe, source revision and block ID scope cache reuse for mixed Markdown files.
func (s *Service) GetDiagram(ctx context.Context, session *library.Session, entry library.Entry,
	providerID, kind string, locator documents.DiagramLocator, bounds int) (Artifact, error) {
	if entry.ID < 1 || entry.Ignored || locator.ResourceID != strconv.FormatInt(entry.ID, 10) ||
		locator.BlockID == "" || locator.FileRevision == "" {
		return Artifact{}, errors.New("expected an exact diagram block locator")
	}
	end, err := session.BeginWork()
	if err != nil {
		return Artifact{}, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(session.Context, cancel)
	defer stop()
	return s.get(ctx, session, entry, bounds, CoverStyle{}, &diagramThumbnail{providerID, kind, locator})
}

func (s *Service) get(ctx context.Context, session *library.Session, entry library.Entry,
	bounds int, cover CoverStyle, diagram *diagramThumbnail) (Artifact, error) {
	if bounds != 128 && bounds != 256 {
		return Artifact{}, errors.New("thumbnail bounds must be 128 or 256 pixels")
	}
	select {
	case s.admission <- struct{}{}:
	case <-ctx.Done():
		return Artifact{}, ctx.Err()
	}
	releaseAdmission := true
	defer func() {
		if releaseAdmission {
			<-s.admission
		}
	}()
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	providerID, typeID := entry.Type.Provider, entry.Type.ID
	if diagram != nil {
		providerID, typeID = diagram.providerID, diagram.kind
	}
	kind, provider, ok := s.providers.ResourceType(providerID, typeID)
	if !ok || entry.Directory || entry.Symlink {
		return Artifact{}, errors.New("asset has no enabled preview provider")
	}
	var root library.Root
	for _, mounted := range session.Workspace.Roots {
		if mounted.ID == entry.RootID {
			root = mounted
		}
	}
	if root.ID == "" {
		return Artifact{}, errors.New("thumbnail source is outside the workspace")
	}
	policyGeneration, err := session.CheckProcessing(ctx, entry)
	if err != nil {
		return Artifact{}, err
	}
	transferAdmission := func() { releaseAdmission = false }
	if diagram != nil {
		if !provider.Builtin || kind.Renderer != "mermaid" {
			return Artifact{}, errors.New("the diagram provider is unavailable")
		}
		source, err := documents.ReadDiagramSource(ctx, root, entry, diagram.kind, diagram.locator.FileRevision)
		if err != nil {
			return Artifact{}, err
		}
		position := slices.IndexFunc(source.Blocks, func(block documents.MarkdownDiagram) bool {
			return block.ID == diagram.locator.BlockID
		})
		if position < 0 {
			return Artifact{}, errors.New("the thumbnail diagram block is unavailable")
		}
		hash := thumbnailKey(session, root, entry, provider, entry.Relative, kind.Renderer, bounds)
		for _, value := range []string{diagram.kind, source.Revision, diagram.locator.BlockID} {
			_, _ = hash.Write([]byte(value + "\x00"))
		}
		block := source.Blocks[position]
		request := &flight{session: session, entry: entry, root: root, diagram: diagram,
			owner:    sdk.OwnerRef{ProviderID: provider.ID, Generation: provider.Generation, Scope: session.Scope()},
			artifact: Artifact{Info: sdk.Inspection{Title: block.Title}}, policyGeneration: policyGeneration}
		return s.getPrepared(ctx, request, hex.EncodeToString(hash.Sum(nil)), []byte(block.Body),
			kind.Renderer, bounds, 0, transferAdmission)
	}
	original, err := root.OpenRegularFile(entry.Relative)
	if err != nil {
		return Artifact{}, err
	}
	if err := original.Close(); err != nil {
		return Artifact{}, err
	}
	var info sdk.Inspection
	format := ""
	if provider.Builtin {
		format = commonFormat(provider.ID, filepath.Ext(entry.Relative))
	}
	var commonRevision uint64
	var pixelLimit int64
	sourceLimit := int64(documents.SourceLimit)
	if format != "" {
		settings, revision, _ := s.CommonSettings()
		commonRevision = revision
		if !slices.Contains(settings.EnabledFormats, format) {
			return Artifact{}, errors.New("thumbnail generation for this format is disabled")
		}
		bounds = settings.bounds(bounds)
		sourceLimit = int64(settings.MaxSourceMiB) << 20
		pixelLimit = int64(settings.MaxDecodeMegapixels) * 1_000_000
		if entry.Size > sourceLimit {
			return Artifact{}, errors.New("thumbnail source exceeds the configured file size limit")
		}
	}
	action := "inspect"
	if selected, ok := s.providers.CapabilityAction(provider.ID, entry.Type.ID, "preview"); ok {
		action = selected
	}
	err = s.providers.Call(ctx, session.Scope(), provider.ID, action,
		sdk.FileRequest{Root: root.Path, Path: filepath.Join(root.Path, filepath.FromSlash(entry.Relative))}, &info)
	if err != nil {
		return Artifact{}, err
	}
	if format != "" && (format != "svg" && !strings.EqualFold(info.Detail, format) ||
		format != "ico" && int64(info.Width)*int64(info.Height) > pixelLimit) {
		return Artifact{Info: info}, errors.New("thumbnail format or dimensions exceed the configured decode limits")
	}
	relative, renderer := entry.Relative, kind.Renderer
	if info.Preview != nil {
		relative, renderer = info.Preview.Path, info.Preview.Kind
	}
	if renderer == "" {
		if session.ProcessingGeneration() != policyGeneration {
			return Artifact{}, errors.New("resource processing policy changed")
		}
		return Artifact{Info: info}, nil
	}
	file, err := root.OpenRegularFile(relative)
	if err != nil {
		return Artifact{}, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return Artifact{}, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > sourceLimit ||
		relative == entry.Relative && (stat.Size() != entry.Size || stat.ModTime().UnixNano() != entry.Modified) {
		return Artifact{}, errors.New("thumbnail source changed or exceeds its byte budget")
	}
	data, err := io.ReadAll(io.LimitReader(file, sourceLimit+1))
	if err != nil || int64(len(data)) > sourceLimit {
		return Artifact{}, errors.New("thumbnail source could not be read within its byte budget")
	}
	hash := thumbnailKey(session, root, entry, provider, relative, renderer, bounds)
	if cover.Background != "" {
		_, _ = hash.Write([]byte("document-cover\x00" + cover.Background + "\x00"))
	}
	if format != "" {
		_, _ = hash.Write([]byte(format + "\x00" + strconv.FormatInt(sourceLimit, 10) + "\x00" + strconv.FormatInt(pixelLimit, 10) + "\x00"))
	}
	_, _ = hash.Write(data)
	rendered := data
	preparedKind := renderer
	var dependencies []documents.Dependency
	if s.compilers[renderer] != nil {
		compiled, resolved, err := s.compilers.Prepare(ctx, renderer, data, session.Workspace, root,
			documents.CompileOptions{Palette: cover.Palette})
		if err != nil {
			return Artifact{}, err
		}
		preparedKind, rendered, dependencies = compiled.Kind, []byte(compiled.Body), resolved
		_, _ = hash.Write(rendered)
	}
	request := &flight{
		owner:    sdk.OwnerRef{ProviderID: provider.ID, Generation: provider.Generation, Scope: session.Scope()},
		artifact: Artifact{Info: info}, session: session, entry: entry, root: root, relative: relative,
		sourceLimit: sourceLimit, commonRevision: commonRevision, sourceHash: sha256.Sum256(data), dependencies: dependencies,
		coverBackground: cover.Background, policyGeneration: policyGeneration,
	}
	return s.getPrepared(ctx, request, hex.EncodeToString(hash.Sum(nil)), rendered, preparedKind, bounds, pixelLimit, transferAdmission)
}

func (s *Service) getPrepared(ctx context.Context, request *flight, cacheKey string, rendered []byte,
	preparedKind string, bounds int, pixelLimit int64, transferAdmission func()) (Artifact, error) {
	session := request.session
	workspace, cacheName := session.Workspace.ID, cacheKey+".png"
	generation, releaseCache := s.cacheLease(workspace, cacheName)
	defer releaseCache()
	key := session.Scope() + ":" + strconv.FormatUint(generation, 10) + ":" + strconv.FormatUint(request.commonRevision, 10) + ":" +
		strconv.FormatUint(request.policyGeneration, 10) + ":" + cacheKey
	s.mu.Lock()
	if s.closed || s.context.Err() != nil {
		s.mu.Unlock()
		return Artifact{}, errors.New("thumbnail service is closing")
	}
	current := s.flights[key]
	if current == nil {
		life, cancel := context.WithCancel(session.Context)
		current = request
		current.artifact.Key = rand.Text()
		current.done, current.cancel = make(chan struct{}), cancel
		s.flights[key] = current
		s.artifacts[current.artifact.Key] = current
		transferAdmission()
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			defer func() { <-s.admission }()
			s.generate(life, current, workspace, cacheName, generation, rendered, preparedKind, bounds, pixelLimit)
		}()
	}
	current.users++
	s.mu.Unlock()
	defer s.release(key, current)
	select {
	case <-ctx.Done():
		return Artifact{}, ctx.Err()
	case <-current.done:
		if !current.policyCurrent() {
			return Artifact{}, errors.New("resource processing policy changed")
		}
		if !s.available(current.owner) || !s.commonCurrent(current.commonRevision) {
			return Artifact{}, errors.New("thumbnail provider generation expired")
		}
		return current.artifact, current.err
	}
}

func thumbnailKey(session *library.Session, root library.Root, entry library.Entry,
	provider plugins.Package, relative, renderer string, bounds int) hash.Hash {
	digest := sha256.New()
	recipe := "recipe-1"
	if renderer == "mermaid" || renderer == "class" || renderer == "mindmap" {
		recipe = "diagram-recipe-6"
		if provider.ID == "class-diagrams" {
			recipe = "class-diagram-recipe-7"
		}
	}
	for _, value := range []string{session.Workspace.ID, root.ID, provider.ID, provider.Generation,
		strconv.FormatInt(entry.ID, 10), relative, renderer, strconv.Itoa(bounds), recipe} {
		_, _ = digest.Write([]byte(value + "\x00"))
	}
	return digest
}

func (s *Service) generate(ctx context.Context, current *flight, workspace, name string, generation uint64,
	data []byte, kind string, bounds int, pixelLimit int64) {
	defer close(current.done)
	defer current.cancel()
	if current.diagram != nil {
		end, err := current.session.BeginWork()
		if err != nil {
			current.err = err
			return
		}
		defer end()
	}
	if err := ctx.Err(); err != nil {
		current.err = err
		return
	}
	pixels, err := s.readCache(ctx, workspace, name, generation, bounds)
	cached := err == nil
	if err != nil {
		task := current.session.StartTask(ctx, tasks.Spec{Kind: "cache.thumbnail", Target: current.entry.Name, Phase: "rendering"}, nil)
		defer task.Finish()
		if kind == "image" {
			pixels, err = media.ThumbnailWithin(data, bounds, pixelLimit)
		} else if kind == "svg" || kind == "mermaid" {
			pixels, err = s.renderer.Render(ctx, rendering.Source{
				Kind: kind, Body: string(data), CoverBackground: current.coverBackground,
			}, bounds)
		} else {
			err = errors.New("provider returned an unsupported preview source")
		}
	}
	if err == nil && current.diagram != nil {
		err = current.verify(ctx)
	}
	if err == nil && ctx.Err() == nil && s.available(current.owner) && s.commonCurrent(current.commonRevision) && current.policyCurrent() {
		if !validPixels(pixels, bounds) {
			err = errors.New("renderer exceeded the thumbnail pixel or byte budget")
		} else if !cached {
			// A disposable cache failure must not prevent the live preview.
			_ = s.storeCache(ctx, workspace, name, generation, pixels)
		}
	} else if err == nil {
		err = errors.New("thumbnail request expired")
	}
	if err == nil {
		current.artifact.PNG = pixels
	}
	current.err = err
}

func (s *Service) available(owner sdk.OwnerRef) bool {
	provider, ok := s.providers.Find(owner.ProviderID)
	return ok && provider.Generation == owner.Generation && s.context.Err() == nil && s.providers.ScopeAvailable(owner.Scope)
}

func (s *Service) commonCurrent(revision uint64) bool {
	return revision == 0 || revision == s.CommonRevision()
}

func (f *flight) policyCurrent() bool {
	return f.session.ProcessingGeneration() == f.policyGeneration
}

func (s *Service) release(key string, current *flight) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current.users--
	if current.users == 0 {
		select {
		case <-current.done:
			if current.err != nil {
				delete(s.flights, key)
				delete(s.artifacts, current.artifact.Key)
				return
			}
			s.order = slices.DeleteFunc(s.order, func(existing string) bool { return existing == key })
			s.order = append(s.order, key)
			for len(s.order) > 64 {
				old := s.order[0]
				s.order = s.order[1:]
				if entry := s.flights[old]; entry != nil && entry.users == 0 {
					delete(s.flights, old)
					delete(s.artifacts, entry.artifact.Key)
				}
			}
		default:
			current.cancel()
			delete(s.flights, key)
			delete(s.artifacts, current.artifact.Key)
		}
	}
}

func (s *Service) Read(ctx context.Context, scope, key string, offset, limit int) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	current := s.artifacts[key]
	s.mu.Unlock()
	if current == nil || current.owner.Scope != scope || !s.available(current.owner) || !s.commonCurrent(current.commonRevision) || !current.policyCurrent() {
		return nil, false, errors.New("thumbnail artifact is unavailable in this scope")
	}
	select {
	case <-current.done:
	default:
		return nil, false, errors.New("thumbnail is still rendering")
	}
	if current.err != nil {
		return nil, false, current.err
	}
	if offset < 0 || offset > len(current.artifact.PNG) || limit < 1 || limit > 64<<10 {
		return nil, false, errors.New("invalid thumbnail byte range")
	}
	select {
	case s.admission <- struct{}{}:
		defer func() { <-s.admission }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	if err := current.verify(ctx); err != nil {
		return nil, false, err
	}
	if ctx.Err() != nil || current.session.Context.Err() != nil || !s.available(current.owner) || !s.commonCurrent(current.commonRevision) || !current.policyCurrent() {
		return nil, false, errors.New("thumbnail scope expired before publication")
	}
	end := min(len(current.artifact.PNG), offset+limit)
	return current.artifact.PNG[offset:end], end == len(current.artifact.PNG), nil
}

func (f *flight) verify(ctx context.Context) error {
	if err := f.session.Context.Err(); err != nil {
		return err
	}
	entry, err := f.session.Catalog.Find(ctx, f.entry.ID)
	if err != nil || entry.RootID != f.entry.RootID || entry.Relative != f.entry.Relative ||
		entry.Modified != f.entry.Modified || entry.Size != f.entry.Size {
		return errors.New("thumbnail asset revision expired")
	}
	if f.diagram != nil {
		_, err := documents.ReadDiagramSource(ctx, f.root, entry, f.diagram.kind, f.diagram.locator.FileRevision)
		return err
	}
	source, err := f.root.OpenRegularFile(f.relative)
	if err != nil {
		return err
	}
	defer source.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(source, f.sourceLimit+1))
	if err != nil || size > f.sourceLimit || !bytes.Equal(hash.Sum(nil), f.sourceHash[:]) {
		return errors.New("thumbnail dependency revision expired")
	}
	for _, dependency := range f.dependencies {
		if !dependency.Current(ctx) {
			return errors.New("thumbnail artboard dependency revision expired")
		}
	}
	return nil
}

func (s *Service) Close() {
	s.stopMaintenance()
	s.mu.Lock()
	s.closed = true
	for _, current := range s.flights {
		current.cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}
