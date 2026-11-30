package desktop

import (
	"bytes"
	"context"
	"image/png"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/diagramview"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const metadataPage = 128

type fileMetadataPages struct {
	cached  []int
	pending map[int]bool
	version uint64
}

func (pages *fileMetadataPages) reset(cached []int) {
	pages.cached = slices.Clone(cached)
	pages.pending = nil
	pages.version++
}

func (d *Desktop) entryAt(pane *browser, index int) library.Entry {
	return d.fileEntryAt(pane, nil, index)
}

func (d *Desktop) fileEntryAt(pane *browser, column *fileColumn, index int) library.Entry {
	rows, entries, pages := pane.rows, pane.entries, &pane.metadata
	if column != nil {
		rows, entries, pages = column.rows, column.entries, &column.metadata
	}
	row := rows[index]
	entry, ready := entries[row.ID]
	if ready {
		return entry
	}
	if entries != nil {
		d.loadMetadataPage(pane, column, rows, entries, pages, index/metadataPage*metadataPage)
	}
	return library.Entry{ID: row.ID, Name: row.Name, Directory: row.Directory, Ignored: row.Ignored, Symlink: row.Symlink}
}

func (d *Desktop) loadMetadataPage(pane *browser, column *fileColumn, rows []library.Reference,
	entries map[int64]library.Entry, pages *fileMetadataPages, start int) {
	if pages.pending[start] || slices.Contains(pages.cached, start) {
		return
	}
	session := d.paneSession(pane)
	if session == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	if pages.pending == nil {
		pages.pending = make(map[int]bool)
	}
	pages.pending[start] = true
	revision, version := pane.revision, pages.version
	visible := rows[start:min(start+metadataPage, len(rows))]
	go func() {
		defer end()
		metadata, err := session.Catalog.Read(session.Context, visible)
		d.window.Update(func() {
			if pages.version != version {
				return
			}
			delete(pages.pending, start)
			if d.closing || d.paneSession(pane) != session || pane.revision != revision ||
				column != nil && !slices.Contains(pane.columns.parents(), column) {
				return
			}
			if err != nil {
				d.report(err)
				return
			}
			for _, entry := range metadata {
				entries[entry.ID] = entry
			}
			pages.cached = append(pages.cached, start)
			if len(pages.cached) > 8 {
				old := pages.cached[0]
				pages.cached = pages.cached[1:]
				for _, row := range rows[old:min(old+metadataPage, len(rows))] {
					if row.ID > 0 {
						delete(entries, row.ID)
					}
				}
			}
		})
	}()
}

type assetKey struct {
	workspace          string
	id, revision       int64
	size               int64
	providerGeneration string
	thumbnailRevision  uint64
	policyGeneration   uint64
	cover              thumbnails.CoverStyle
	diagramProvider    string
	diagram            documents.DiagramLocator
}

type assetInspection struct {
	info    sdk.Inspection
	bitmap  *ui.Bitmap
	err     error
	pending bool
}

func (d *Desktop) inspectAsset(pane *browser, entry library.Entry, thumbnail bool) assetInspection {
	return d.inspectAssetThumbnail(pane, entry, thumbnails.CoverStyle{})
}

func (d *Desktop) inspectAssetThumbnail(pane *browser, entry library.Entry, cover thumbnails.CoverStyle) assetInspection {
	session := d.paneSession(pane)
	if session == nil || entry.ID <= 0 || entry.Directory || entry.RootID == "" ||
		entry.Type.Provider == "Unregistered" {
		return assetInspection{}
	}
	provider, enabled := d.providers.Find(entry.Type.Provider)
	if !enabled {
		return assetInspection{}
	}
	key := assetKey{workspace: session.Scope(), id: entry.ID, revision: entry.Modified, size: entry.Size,
		providerGeneration: provider.Generation, thumbnailRevision: d.runtime.Thumbnails.CommonRevision(),
		policyGeneration: session.ProcessingGeneration(), cover: cover}
	return d.queueAssetInspection(session, key, func(ctx context.Context) (thumbnails.Artifact, error) {
		if cover.Background != "" {
			return d.runtime.Thumbnails.GetDocumentCover(ctx, session, entry, 256, cover)
		}
		return d.runtime.Thumbnails.Get(ctx, session, entry, 256)
	})
}

func (d *Desktop) inspectDiagramThumbnail(pane *browser, item diagramview.CollectionItem) assetInspection {
	session := d.paneSession(pane)
	entry := item.Entry
	if session == nil || entry.ID <= 0 || entry.Directory || item.Locator.BlockID == "" {
		return assetInspection{}
	}
	provider, kind := pane.collectionProvider, pane.kind
	_, owner, enabled := d.providers.ResourceType(provider, kind)
	if !enabled {
		return assetInspection{}
	}
	key := assetKey{workspace: session.Scope(), id: entry.ID, revision: entry.Modified, size: entry.Size,
		providerGeneration: owner.Generation, thumbnailRevision: d.runtime.Thumbnails.CommonRevision(),
		policyGeneration: session.ProcessingGeneration(), diagramProvider: provider, diagram: item.Locator}
	return d.queueAssetInspection(session, key, func(ctx context.Context) (thumbnails.Artifact, error) {
		return d.runtime.Thumbnails.GetDiagram(ctx, session, entry, provider, kind, item.Locator, 256)
	})
}

func (d *Desktop) queueAssetInspection(session *library.Session, key assetKey,
	fetch func(context.Context) (thumbnails.Artifact, error)) assetInspection {
	if value, found := d.inspections[key]; found {
		return value
	}
	if d.inspecting >= 4 {
		return assetInspection{}
	}
	d.inspections[key] = assetInspection{pending: true}
	d.inspectionQueue = append(d.inspectionQueue, key)
	if len(d.inspectionQueue) > 192 {
		delete(d.inspections, d.inspectionQueue[0])
		d.inspectionQueue = d.inspectionQueue[1:]
	}
	d.inspecting++
	go func() {
		ctx, cancel := context.WithTimeout(session.Context, 30*time.Second)
		defer cancel()
		var result assetInspection
		artifact, err := fetch(ctx)
		result.info, result.err = artifact.Info, err
		if err == nil && len(artifact.PNG) > 0 {
			result.bitmap, result.err = decodePreviewBitmap(artifact.PNG)
		}
		d.window.Update(func() {
			d.inspecting--
			if _, tracked := d.inspections[key]; tracked && !d.closing {
				d.inspections[key] = result
			}
		})
	}()
	return assetInspection{}
}

func decodePreviewBitmap(data []byte) (*ui.Bitmap, error) {
	bitmap, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(bitmap), nil
}

func (d *Desktop) retryThumbnail(pane *browser, entry library.Entry) {
	session := d.paneSession(pane)
	if session == nil {
		return
	}
	for key := range d.inspections {
		if key.workspace == session.Scope() && key.id == entry.ID {
			delete(d.inspections, key)
		}
	}
}
