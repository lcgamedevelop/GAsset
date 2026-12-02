package thumbnails

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var (
	errSourceChanged      = errors.New("thumbnail source revision expired")
	errPreviewUnavailable = errors.New("asset has no enabled preview provider")
)

type sourceMarker struct {
	Root     string
	Path     string
	Identity string
	Modified int64
	Changed  int64
	Size     int64
}

func markSource(file *os.File, root, path string) (sourceMarker, error) {
	info, err := file.Stat()
	if err != nil {
		return sourceMarker{}, err
	}
	id, err := library.FileIdentity(file)
	if err != nil {
		return sourceMarker{}, err
	}
	changed, err := sourceChangeTime(file, info)
	return sourceMarker{Root: root, Path: path, Identity: id, Modified: info.ModTime().UnixNano(),
		Changed: changed, Size: info.Size()}, err
}

type previewSource struct {
	session        *library.Session
	entry          library.Entry
	root           library.Root
	owner          sdk.OwnerRef
	pkg            plugins.Package
	kind           sdk.ResourceType
	diagram        *diagramThumbnail
	cover          CoverStyle
	access         Access
	policy         uint64
	common         uint64
	epoch          uint64
	deliveryBounds int
	bounds         int
	pixels         int64
	limit          int64
	format         string
	alias          string
	recipe         string
}

type preparedPreview struct {
	alias   cachedPreview
	content string
	data    []byte
	kind    string
	extra   []previewInput
	action  string
}

type previewInput struct {
	role string
	data []byte
}

func keyOf(parts ...string) string {
	digest := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(digest, "%d:", len(part))
		_, _ = io.WriteString(digest, part)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func sourceRoot(session *library.Session, id string) (library.Root, bool) {
	for _, root := range session.Workspace.Roots {
		if root.ID == id {
			return root, true
		}
	}
	return library.Root{}, false
}

func (s *Service) source(ctx context.Context, session *library.Session, entry library.Entry, request Request,
	cover CoverStyle, diagram *diagramThumbnail) (previewSource, error) {
	if request.Bounds != 128 && request.Bounds != 256 {
		return previewSource{}, errors.New("thumbnail bounds must be 128 or 256 pixels")
	}
	if entry.ID < 1 || entry.Directory || entry.Symlink || !request.Access.permits(entry.RootID, entry.Relative) {
		return previewSource{}, errPreviewUnavailable
	}
	providerID, typeID := entry.Type.Provider, entry.Type.ID
	if diagram != nil {
		providerID, typeID = diagram.providerID, diagram.kind
	}
	kind, provider, ok := s.providers.ResourceType(providerID, typeID)
	if !ok {
		return previewSource{}, errPreviewUnavailable
	}
	root, ok := sourceRoot(session, entry.RootID)
	if !ok {
		return previewSource{}, errSourceChanged
	}
	generation, err := session.CheckProcessing(ctx, entry)
	if err != nil {
		return previewSource{}, err
	}
	ref := previewSource{
		session: session, entry: entry, root: root, pkg: provider, kind: kind, diagram: diagram, cover: cover,
		owner:  sdk.OwnerRef{ProviderID: provider.ID, Generation: provider.Generation, Scope: session.Scope()},
		access: request.Access, policy: generation, epoch: s.CacheRevision(session.Workspace.ID),
		deliveryBounds: request.Bounds, bounds: request.Bounds, limit: documents.SourceLimit, pixels: 32_000_000,
	}
	if provider.Builtin {
		ref.format = commonFormat(provider.ID, filepath.Ext(entry.Relative))
	}
	settings, revision, _ := s.CommonSettings()
	_, workerRender := s.providers.CapabilityAction(provider.ID, typeID, sdk.ThumbnailCapability)
	if ref.format != "" || workerRender {
		ref.common = revision
		if ref.format != "" && !slices.Contains(settings.EnabledFormats, ref.format) {
			return previewSource{}, errors.New("thumbnail generation for this format is disabled")
		}
		ref.bounds = settings.bounds()
		if settings.SizeMode != "Automatic" {
			ref.deliveryBounds = ref.bounds
		}
		ref.limit = int64(settings.MaxSourceMiB) << 20
		ref.pixels = int64(settings.MaxDecodeMegapixels) * 1_000_000
	}
	if entry.Size > ref.limit {
		return previewSource{}, errors.New("thumbnail source exceeds the configured file size limit")
	}
	palette := documents.IdentifyPalette(cover.Palette)
	ref.recipe = keyOf("thumbnail-recipe-2", provider.ID, provider.Version, kind.ID, kind.Renderer,
		strconv.Itoa(ref.bounds), strconv.FormatInt(ref.pixels, 10), cover.Background, palette.Revision)
	if provider.RenderDigest != "" {
		ref.recipe = keyOf(ref.recipe, provider.RenderDigest)
	}
	if workerRender {
		ref.recipe = keyOf(ref.recipe, ref.decoderFormat())
	}
	ref.alias = keyOf(session.Workspace.ID, root.ID, root.Path, strconv.FormatInt(entry.ID, 10),
		entry.Relative, provider.Generation, ref.recipe)
	if diagram != nil {
		ref.alias = keyOf(ref.alias, diagram.locator.BlockID, diagram.locator.FileRevision)
	}
	return ref, nil
}

func (r previewSource) decoderFormat() string {
	if r.format != "" {
		return r.format
	}
	return stringsFormat(r.entry.Relative)
}

func stringsFormat(path string) string {
	ext := filepath.Ext(path)
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

func (r previewSource) open(root library.Root, relative string) (*os.File, sourceMarker, error) {
	if !r.access.permits(root.ID, relative) {
		return nil, sourceMarker{}, errors.New("preview dependency is outside the granted scope")
	}
	if root.ID != r.root.ID || relative != r.entry.Relative {
		_, err := r.session.CheckProcessing(r.session.Context, library.Entry{RootID: root.ID, Relative: relative})
		if err != nil {
			return nil, sourceMarker{}, err
		}
	}
	file, err := root.OpenRegularFile(relative)
	if err != nil {
		return nil, sourceMarker{}, err
	}
	marker, err := markSource(file, root.ID, relative)
	if err == nil && r.root.ID == root.ID && relative == r.entry.Relative &&
		(marker.Modified != r.entry.Modified || marker.Size != r.entry.Size) {
		err = errSourceChanged
	}
	if err != nil {
		_ = file.Close()
		return nil, sourceMarker{}, err
	}
	return file, marker, nil
}

func (r previewSource) current(ctx context.Context, markers []sourceMarker) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entry, err := r.session.Catalog.Find(ctx, r.entry.ID)
	if err != nil || entry.RootID != r.entry.RootID || entry.Relative != r.entry.Relative ||
		entry.Modified != r.entry.Modified || entry.Size != r.entry.Size || entry.Type != r.entry.Type ||
		entry.Directory || entry.Symlink || entry.Ignored {
		return errSourceChanged
	}
	generation, err := r.session.CheckProcessing(ctx, entry)
	if err != nil || generation != r.policy {
		return errors.New("resource processing policy changed")
	}
	for _, marker := range markers {
		root, ok := sourceRoot(r.session, marker.Root)
		if !ok {
			return errSourceChanged
		}
		file, current, err := r.open(root, marker.Path)
		if err != nil {
			return err
		}
		_ = file.Close()
		if current != marker {
			return errSourceChanged
		}
	}
	return nil
}

func (s *Service) prepare(ctx context.Context, ref previewSource) (preparedPreview, error) {
	result := preparedPreview{}
	original, marker, err := ref.open(ref.root, ref.entry.Relative)
	if err != nil {
		return result, err
	}
	defer original.Close()
	result.alias.Markers = []sourceMarker{marker}
	if ref.diagram != nil {
		if !ref.pkg.Builtin || ref.kind.Renderer != "mermaid" {
			return result, errPreviewUnavailable
		}
		source, err := documents.ReadDiagramSource(ctx, ref.root, ref.entry, ref.diagram.kind, ref.diagram.locator.FileRevision)
		if err != nil {
			return result, err
		}
		for _, block := range source.Blocks {
			if block.ID == ref.diagram.locator.BlockID {
				result.alias.Info.Title, result.kind = block.Title, ref.kind.Renderer
				result.content, result.data = keyOf(ref.recipe, ref.diagram.kind, block.Body), []byte(block.Body)
				return result, nil
			}
		}
		return result, errPreviewUnavailable
	}
	if capability, ok := s.providers.ResourceCapability(ref.owner.ProviderID, ref.kind.ID, sdk.ThumbnailCapability); ok {
		result.action = capability.Action
		if ref.format != "" {
			// Keep the existing inspected image metadata, including ICO dimensions.
			if err := s.inspect(ctx, ref, &result.alias.Info); err != nil {
				return result, err
			}
			if err := ref.checkImage(result.alias.Info); err != nil {
				return result, err
			}
		}
		result.data, err = io.ReadAll(io.LimitReader(contextReader{ctx, original}, ref.limit+1))
		if err != nil || int64(len(result.data)) > ref.limit {
			return result, errors.New("thumbnail input could not be read within its byte budget")
		}
		digests := []string{ref.recipe, fmt.Sprintf("%x", sha256.Sum256(result.data))}
		if capability.PlanAction != "" {
			extra, err := s.prepareDependencies(ctx, ref, capability.PlanAction, ref.limit-int64(len(result.data)))
			if err != nil {
				return result, err
			}
			result.extra = extra.inputs
			result.alias.Markers = append(result.alias.Markers, extra.markers...)
			digests = append(digests, extra.recipe)
			for _, input := range result.extra {
				digests = append(digests, input.role, fmt.Sprintf("%x", sha256.Sum256(input.data)))
			}
		}
		result.content = keyOf(digests...)
		return result, nil
	}
	if err := s.inspect(ctx, ref, &result.alias.Info); err != nil {
		return result, err
	}
	if err := ref.checkImage(result.alias.Info); err != nil {
		return result, err
	}
	file, relative := original, ref.entry.Relative
	result.kind = ref.kind.Renderer
	if preview := result.alias.Info.Preview; preview != nil {
		relative, result.kind = preview.Path, preview.Kind
	}
	if result.kind == "" {
		return result, nil
	}
	if relative != ref.entry.Relative {
		file, marker, err = ref.open(ref.root, relative)
		if err != nil {
			return result, err
		}
		defer file.Close()
		result.alias.Markers = append(result.alias.Markers, marker)
	}
	if marker.Size > ref.limit {
		return result, errors.New("thumbnail input exceeds the configured file size limit")
	}
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, ref.limit+1))
	if err != nil || int64(len(data)) > ref.limit {
		return result, errors.New("thumbnail input could not be read within its byte budget")
	}
	digests := []string{ref.recipe, result.kind, fmt.Sprintf("%x", sha256.Sum256(data))}
	result.data = data
	if s.compilers[result.kind] != nil {
		compiled, dependencies, err := s.compilers.Prepare(ctx, result.kind, data, ref.session.Workspace, ref.root,
			documents.CompileOptions{Palette: ref.cover.Palette, PermitAsset: ref.access.permits})
		if err != nil {
			return result, err
		}
		result.kind, result.data = compiled.Kind, []byte(compiled.Body)
		for _, dependency := range dependencies {
			root, path, digest := dependency.Source()
			file, marker, err := ref.open(root, path)
			if err != nil {
				return result, err
			}
			_ = file.Close()
			if !dependency.Current(ctx) {
				return result, errSourceChanged
			}
			result.alias.Markers = append(result.alias.Markers, marker)
			digests = append(digests, fmt.Sprintf("%x", digest))
		}
		digests = append(digests, fmt.Sprintf("%x", sha256.Sum256(result.data)))
	}
	result.content = keyOf(digests...)
	return result, nil
}

func (s *Service) inspect(ctx context.Context, ref previewSource, result *sdk.Inspection) error {
	action := "inspect"
	if selected, ok := s.providers.CapabilityAction(ref.owner.ProviderID, ref.kind.ID, "preview"); ok {
		action = selected
	} else if !slices.Contains(ref.pkg.Actions, action) {
		return nil
	}
	return s.providers.CallOwned(ctx, ref.owner, action,
		sdk.FileRequest{Root: ref.root.Path, Path: filepath.Join(ref.root.Path, filepath.FromSlash(ref.entry.Relative))}, result, false)
}

func (r previewSource) checkImage(info sdk.Inspection) error {
	if r.format != "" && (r.format != "svg" && strings.ToLower(info.Detail) != r.format ||
		r.format != "ico" && int64(info.Width)*int64(info.Height) > r.pixels) {
		return errors.New("thumbnail format or dimensions exceed the configured decode limits")
	}
	return nil
}

type preparedDependencies struct {
	recipe  string
	inputs  []previewInput
	markers []sourceMarker
}

func (s *Service) prepareDependencies(ctx context.Context, ref previewSource, action string, budget int64) (preparedDependencies, error) {
	var plan sdk.ThumbnailPlan
	err := s.providers.CallOwned(ctx, ref.owner, action,
		sdk.FileRequest{Root: ref.root.Path, Path: filepath.Join(ref.root.Path, filepath.FromSlash(ref.entry.Relative))}, &plan, false)
	if err != nil {
		return preparedDependencies{}, err
	}
	if plan.Recipe == "" || len(plan.Recipe) > 128 || len(plan.Dependencies) > 12 {
		return preparedDependencies{}, errors.New("invalid thumbnail provider plan")
	}
	result := preparedDependencies{recipe: plan.Recipe}
	roles := map[string]bool{"source": true}
	for _, dependency := range plan.Dependencies {
		if dependency.Role == "" || len(dependency.Role) > 64 || roles[dependency.Role] {
			return result, errors.New("invalid thumbnail dependency role")
		}
		file, marker, err := ref.open(ref.root, dependency.Path)
		if err != nil {
			return result, err
		}
		data, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, budget+1))
		_ = file.Close()
		if err != nil || int64(len(data)) > budget {
			return result, errors.New("thumbnail dependencies exceed the input budget")
		}
		budget -= int64(len(data))
		roles[dependency.Role] = true
		result.inputs = append(result.inputs, previewInput{role: dependency.Role, data: data})
		result.markers = append(result.markers, marker)
	}
	return result, nil
}
