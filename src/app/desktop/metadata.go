package desktop

import (
	"bytes"
	"context"
	"image/png"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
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

type assetInspection struct {
	info     sdk.Inspection
	bitmap   *ui.Bitmap
	err      error
	pending  bool
	progress remote.PreviewState
}

func (d *Desktop) inspectAssetThumbnail(pane *browser, entry library.Entry, cover thumbnails.CoverStyle) assetInspection {
	session := d.paneSession(pane)
	if session == nil || d.providers == nil || d.runtime == nil || entry.ID <= 0 || entry.Directory || entry.RootID == "" {
		return assetInspection{}
	}
	provider, enabled := d.providers.Find(entry.Type.Provider)
	if !enabled {
		return assetInspection{}
	}
	service := d.runtime.Thumbnails
	id := d.localPreviewIdentity(session, entry, provider.Generation)
	key := previewViewKey{previewIdentity: id, pane: pane, cover: cover}
	return d.observeThumbnail(key, session.Context, func(ctx context.Context, update func(remote.PreviewState)) (thumbnails.Artifact, error) {
		return service.PreviewCover(ctx, session, entry, thumbnails.Request{Bounds: 256, Visible: true}, cover,
			func(phase thumbnails.Phase) { update(remote.PreviewState{Phase: phase}) })
	})
}

func (d *Desktop) inspectDiagramThumbnail(pane *browser, item diagramview.CollectionItem) assetInspection {
	session := d.paneSession(pane)
	entry := item.Entry
	if session == nil || d.providers == nil || d.runtime == nil || entry.ID <= 0 || entry.Directory || item.Locator.BlockID == "" {
		return assetInspection{}
	}
	provider, kind := pane.collectionProvider, pane.kind
	_, owner, enabled := d.providers.ResourceType(provider, kind)
	if !enabled {
		return assetInspection{}
	}
	service := d.runtime.Thumbnails
	id := d.localPreviewIdentity(session, entry, owner.Generation)
	key := previewViewKey{previewIdentity: id, pane: pane, diagram: item.Locator}
	return d.observeThumbnail(key, session.Context, func(ctx context.Context, update func(remote.PreviewState)) (thumbnails.Artifact, error) {
		return service.PreviewDiagram(ctx, session, entry, provider, kind, item.Locator, thumbnails.Request{Bounds: 256, Visible: true},
			func(phase thumbnails.Phase) { update(remote.PreviewState{Phase: phase}) })
	})
}

func decodePreviewBitmap(data []byte) (*ui.Bitmap, error) {
	bitmap, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(bitmap), nil
}
