package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type previewIdentity struct {
	scope, root, path, revision, provider string
	id                                    int64
	common, policy, cache                 uint64
}

type previewViewKey struct {
	previewIdentity
	cover     thumbnails.CoverStyle
	diagram   documents.DiagramLocator
	pane      *browser
	inspector bool
}

type previewDemand struct {
	frame  uint64
	cancel context.CancelFunc
	state  assetInspection
}

type thumbnailViews struct {
	active   map[previewViewKey]*previewDemand
	failures map[previewViewKey]assetInspection
	workers  int
}

type previewFetch func(context.Context, func(remote.PreviewState)) (thumbnails.Artifact, error)

func (d *Desktop) observeThumbnail(key previewViewKey, life context.Context, fetch previewFetch) assetInspection {
	views := &d.thumbnailViews
	if d.closing || life == nil || life.Err() != nil {
		return assetInspection{}
	}
	if demand := views.active[key]; demand != nil {
		demand.frame = d.treeFrame
		return demand.state
	}
	if failed, found := views.failures[key]; found {
		return failed
	}
	if views.workers >= 12 {
		return assetInspection{}
	}
	if views.active == nil {
		views.active = make(map[previewViewKey]*previewDemand)
		views.failures = make(map[previewViewKey]assetInspection)
	}
	ctx, cancel := context.WithTimeout(life, 45*time.Second)
	demand := &previewDemand{frame: d.treeFrame, cancel: cancel, state: assetInspection{
		pending: true, progress: remote.PreviewState{Phase: thumbnails.Checking},
	}}
	views.active[key] = demand
	views.workers++
	go func() {
		defer cancel()
		artifact, err := fetch(ctx, func(progress remote.PreviewState) {
			d.window.Update(func() {
				if !d.closing && views.active[key] == demand {
					demand.state.progress = progress
				}
			})
		})
		state := assetInspection{info: artifact.Info, err: err}
		if err == nil && len(artifact.PNG) > 0 {
			state.bitmap, state.err = decodePreviewBitmap(artifact.PNG)
		}
		d.window.Update(func() {
			views.workers--
			if d.closing || views.active[key] != demand {
				return
			}
			demand.state = state
			if state.err != nil {
				if len(views.failures) >= 512 {
					clear(views.failures)
				}
				views.failures[key] = state
			}
		})
	}()
	return demand.state
}

func (d *Desktop) releaseHiddenThumbnails() {
	for key, demand := range d.thumbnailViews.active {
		if demand.frame != d.treeFrame || d.closing {
			demand.cancel()
			delete(d.thumbnailViews.active, key)
		}
	}
}

func (d *Desktop) retryPreview(id previewIdentity) {
	for key := range d.thumbnailViews.failures {
		if key.previewIdentity == id {
			delete(d.thumbnailViews.failures, key)
		}
	}
	for key, demand := range d.thumbnailViews.active {
		if key.previewIdentity == id && demand.state.err != nil {
			demand.cancel()
			delete(d.thumbnailViews.active, key)
		}
	}
}

func (d *Desktop) localThumbnail(pane *browser, entry library.Entry, inspector bool) (assetInspection, previewIdentity) {
	session := d.paneSession(pane)
	if session == nil || d.providers == nil || d.runtime == nil || entry.ID <= 0 || entry.Directory || entry.Symlink || entry.Ignored || entry.RootID == "" {
		return assetInspection{}, previewIdentity{}
	}
	owner, enabled := d.providers.Find(entry.Type.Provider)
	if !enabled {
		return assetInspection{}, previewIdentity{}
	}
	kind, _, found := d.providers.ResourceType(entry.Type.Provider, entry.Type.ID)
	_, renderer := d.providers.CapabilityAction(owner.ID, entry.Type.ID, sdk.ThumbnailCapability)
	if !inspector && (!found || kind.Renderer == "" && !renderer && owner.ID != "unity" && owner.ID != "dcc") {
		return assetInspection{}, previewIdentity{}
	}
	service := d.runtime.Thumbnails
	id := d.localPreviewIdentity(session, entry, owner.Generation)
	key := previewViewKey{previewIdentity: id, pane: pane, inspector: inspector}
	state := d.observeThumbnail(key, session.Context, func(ctx context.Context, update func(remote.PreviewState)) (thumbnails.Artifact, error) {
		return service.Preview(ctx, session, entry, thumbnails.Request{Bounds: 256, Visible: !inspector},
			func(phase thumbnails.Phase) { update(remote.PreviewState{Phase: phase}) })
	})
	return state, id
}

func (d *Desktop) localPreviewIdentity(session *library.Session, entry library.Entry, providerGeneration string) previewIdentity {
	service := d.runtime.Thumbnails
	return previewIdentity{
		scope: session.Scope(), root: entry.RootID, path: entry.Relative, id: entry.ID,
		revision: strconv.FormatInt(entry.Modified, 10) + ":" + strconv.FormatInt(entry.Size, 10),
		provider: providerGeneration, common: service.CommonRevision(), policy: session.ProcessingGeneration(),
		cache: service.CacheRevision(session.Workspace.ID),
	}
}

func (d *Desktop) thumbnailBody(c *ui.Context, state assetInspection, name string, icon func(), cover float32) {
	if state.bitmap != nil {
		ui.Image(c, state.bitmap).Label(name).Fit(ui.Contain).Fill()
		return
	}
	label := thumbnailStatus(c, state)
	if state.progress.Phase == thumbnails.Rendering && state.pending {
		if c.Preferences().ReduceMotion {
			ui.Icon(c, thumbnailPendingGlyph).Size(22, 22).TextColor(c.Theme().Accent).Label(label)
		} else {
			ui.Spinner(c).Label(label)
		}
	} else if state.progress.Phase == thumbnails.Syncing && state.pending {
		size := min(cover/3, 24)
		ui.Icon(c, thumbnailDownloadGlyph).Size(size, size).TextColor(c.Theme().Accent)
		total := state.progress.Total
		if total > 0 {
			value := float32(state.progress.Received) / float32(total)
			box := ui.Column(c.Key("sync-preview-progress")).Width(min(cover, 96))
			shown := box.AnimateTo("value", value, ui.Animation{Duration: 120 * time.Millisecond})
			box.Children(func() { ui.Progress(c, float64(shown)).FillWidth().Label(label) })
		}
	} else {
		icon()
	}
}

func thumbnailStatus(c *ui.Context, state assetInspection) string {
	switch {
	case errors.Is(state.err, thumbnails.ErrCancelled):
		return filesLabel(c, "preview.cancelled")
	case state.err != nil:
		return filesLabel(c, "preview.content_unavailable")
	case !state.pending:
		return ""
	}
	switch state.progress.Phase {
	case thumbnails.Queued:
		return filesLabel(c, "preview.queued")
	case thumbnails.Rendering:
		return filesLabel(c, "preview.generating")
	case thumbnails.Syncing:
		return filesLabel(c, "preview.syncing")
	default:
		return ""
	}
}

func (d *Desktop) previewProblem(c *ui.Context, state assetInspection, id previewIdentity) {
	if state.err == nil {
		return
	}
	raw := state.err.Error()
	key := "preview.decode_failure"
	permanent := errors.Is(state.err, thumbnails.ErrUnavailable) || strings.HasPrefix(raw, "unsupported ")
	switch {
	case errors.Is(state.err, thumbnails.ErrCancelled):
		key = "preview.cancelled"
	case permanent:
		key = "preview.content_unsupported"
	case !strings.HasPrefix(raw, "cannot decode ") && (strings.Contains(raw, "budget") || strings.Contains(raw, "limit")):
		key = "preview.decode_limit"
	case errors.Is(state.err, remote.ErrPermission):
		key = "preview.content_unavailable"
	}
	ui.Text(c, filesLabel(c, key)).Tooltip(raw).Wrap().FillWidth().TextColor(c.Theme().TextMuted)
	if !permanent {
		ui.Button(c.Key("retry-file-thumbnail"), filesLabel(c, "preview.retry")).FillWidth().
			OnClick(func() { d.retryPreview(id) })
	}
}

var thumbnailDownloadGlyph = outlineIcon(`<path d="M12 3v12m-4-4 4 4 4-4M4 16v4h16v-4"/>`)

var thumbnailPendingGlyph = outlineIcon(`<path d="M20 12a8 8 0 1 1-8-8"/>`)
