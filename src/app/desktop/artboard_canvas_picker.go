package desktop

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type artboardCanvasPicker struct {
	session *library.Session
	owner   sdk.OwnerRef
	cursors []string
	page    artboard.CanvasPage
	loading bool
}

type artboardCanvasBrowseInput struct {
	Direction string `json:"direction" jsonschema:"first, previous, or next"`
	Event     string `json:"event,omitempty"`
	Value     string `json:"value,omitempty"`
}

type artboardCanvasBrowseResult struct {
	Items       []artboard.CanvasItem `json:"items"`
	HasPrevious bool                  `json:"has_previous"`
	HasNext     bool                  `json:"has_next"`
}

func (p *artboardCanvasPicker) state() artboardCanvasBrowseResult {
	items := p.page.Items
	if items == nil {
		items = []artboard.CanvasItem{}
	}
	return artboardCanvasBrowseResult{Items: items, HasPrevious: len(p.cursors) > 1, HasNext: p.page.Cursor != ""}
}

func (d *Desktop) artboardCanvasPickerFor(pane *browser, session *library.Session, owner sdk.OwnerRef) *artboardCanvasPicker {
	if picker := pane.artboardPicker; picker != nil && picker.session == session && picker.owner == owner {
		return picker
	}
	pane.artboardPicker = &artboardCanvasPicker{session: session, owner: owner}
	return pane.artboardPicker
}

func (d *Desktop) artboardPickerActive(pane *browser, picker *artboardCanvasPicker) bool {
	if d.browser() != pane || pane.artboardPicker != picker {
		return false
	}
	session, owner := picker.session, picker.owner
	return d.activeArtboardView(session, owner.ProviderID, owner.Generation) ||
		d.activeArtboardBrowser(session, owner.ProviderID, owner.Generation)
}

func (d *Desktop) refreshArtboardCanvasPicker() {
	preview := &d.preview
	if !preview.artboardDirect || preview.session == nil || preview.pane == nil {
		return
	}
	pane, session := preview.pane, preview.session
	picker := d.artboardCanvasPickerFor(pane, session, preview.owner)
	// A one-page picker has no navigation button to revisit its expired inventory.
	if !picker.loading && len(picker.cursors) <= 1 && picker.page.Cursor == "" {
		d.browseArtboardCanvases(session.Context, pane, picker, "first", func(_ artboardCanvasBrowseResult, err error) {
			if err != nil && !errors.Is(err, context.Canceled) && d.artboardPickerActive(pane, picker) {
				d.report(err)
			}
		})
	}
}

func (d *Desktop) browseArtboardCanvases(ctx context.Context, pane *browser, picker *artboardCanvasPicker,
	direction string, complete func(artboardCanvasBrowseResult, error)) {
	if !d.artboardPickerActive(pane, picker) {
		complete(artboardCanvasBrowseResult{}, errInactiveArtboardView)
		return
	}
	var cursors []string
	switch direction {
	case "first":
		cursors = []string{""}
	case "next":
		if picker.page.Cursor != "" {
			cursors = append(slices.Clone(picker.cursors), picker.page.Cursor)
		}
	case "previous":
		if len(picker.cursors) > 1 {
			cursors = picker.cursors[:len(picker.cursors)-1]
		}
	default:
		complete(artboardCanvasBrowseResult{}, errors.New("expected a canvas page direction of first, previous, or next"))
		return
	}
	if picker.loading || len(cursors) == 0 {
		complete(picker.state(), nil)
		return
	}
	picker.loading = true
	go func() {
		cursor := cursors[len(cursors)-1]
		page, err := artboard.ListCanvases(ctx, picker.session, artboard.CanvasListInput{Cursor: cursor})
		if cursor != "" && errors.Is(err, library.ErrAssetCursorExpired) {
			page, err = artboard.ListCanvases(ctx, picker.session, artboard.CanvasListInput{})
			cursors = []string{""}
		}
		d.window.Update(func() {
			picker.loading = false
			if ctx.Err() != nil || !d.artboardPickerActive(pane, picker) {
				complete(artboardCanvasBrowseResult{}, context.Canceled)
				return
			}
			if err == nil {
				picker.cursors, picker.page = cursors, page
			}
			complete(picker.state(), err)
		})
	}()
}

func (d *Desktop) artboardCanvasMenu(c *ui.Context) {
	preview := &d.preview
	pane := preview.pane
	if pane == nil || pane.artboardPicker == nil {
		return
	}
	picker := pane.artboardPicker
	state := picker.state()
	if len(state.Items) == 0 {
		return
	}
	label := func(key string) string { return surfaceLabel(c.Locale(), artboardToolPrefix+key) }
	choose := label("choose_canvas")
	resourceID := strconv.FormatInt(preview.entry.ID, 10)
	selected := choose
	repeats := make(map[string]int, len(state.Items))
	for _, item := range state.Items {
		repeats[item.Path]++
	}
	title := func(item artboard.CanvasItem) string {
		if repeats[item.Path] > 1 {
			return item.Path + " (" + item.RootID + ")"
		}
		return item.Path
	}
	for _, item := range state.Items {
		if item.ResourceID == resourceID {
			selected = title(item)
			break
		}
	}
	ui.PopoverMenuButton(c.Key("artboard-documents"), selected, func(menu *ui.Menu) {
		menu.Item(choose).ID("none").Checked(selected == choose).Chosen()
		for _, item := range state.Items {
			text := title(item)
			if menu.Item(text).ID(item.ResourceID).Tooltip(text).Checked(item.ResourceID == resourceID).Chosen() {
				d.openIndexedArtboard(picker.session.Context, pane, picker.session, picker.owner, item.ResourceID, true, func(err error) {
					if err != nil && !errors.Is(err, context.Canceled) {
						d.report(err)
					}
				})
			}
		}
	}, ui.PopoverMenuButtonOptions{Panel: func(panel ui.Element) { panel.MinWidth(200).MaxHeight(312) }}).
		Width(200).MinWidth(112).Disabled(picker.loading || preview.loading)
	if state.HasPrevious || state.HasNext {
		browse := func(direction string) {
			d.browseArtboardCanvases(picker.session.Context, pane, picker, direction, func(_ artboardCanvasBrowseResult, err error) {
				if err != nil && !errors.Is(err, context.Canceled) {
					d.report(err)
				}
			})
		}
		diagramTextButton(c, "artboard-canvas-previous", label("previous"), !state.HasPrevious || picker.loading).OnClick(func() { browse("previous") })
		diagramTextButton(c, "artboard-canvas-next", label("next"), !state.HasNext || picker.loading).OnClick(func() { browse("next") })
	}
}

func (d *Desktop) openIndexedArtboard(ctx context.Context, pane *browser, session *library.Session, owner sdk.OwnerRef,
	resourceID string, direct bool, complete func(error)) {
	id, err := strconv.ParseInt(resourceID, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != resourceID {
		complete(errors.New("expected an indexed decimal canvas resource ID"))
		return
	}
	active := func() bool {
		return pane == d.browser() && (d.activeArtboardView(session, owner.ProviderID, owner.Generation) ||
			direct && d.activeArtboardBrowser(session, owner.ProviderID, owner.Generation))
	}
	if !active() {
		complete(errInactiveArtboardView)
		return
	}
	d.cancelDocumentResume()
	d.previewOpenRequest++
	openRequest := d.previewOpenRequest
	if preview := &d.preview; direct && preview.full && !preview.loading && preview.entry.ID == id && preview.session == session {
		preview.artboardDirect = true
		preview.artboardOrigin = nil
		d.refreshArtboardCanvasPicker()
		complete(nil)
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		complete(err)
		return
	}
	revision := d.preview.revision
	go func() {
		defer end()
		query, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(session.Context, cancel)
		defer stop()
		entry, err := session.Catalog.Find(query, id)
		d.window.Update(func() {
			if ctx.Err() != nil || !active() || d.preview.revision != revision || d.previewOpenRequest != openRequest {
				complete(context.Canceled)
				return
			}
			if err != nil || entry.Type.Provider != owner.ProviderID || entry.Type.ID != "artboard" ||
				entry.Directory || entry.Symlink || entry.Ignored {
				complete(errors.New("the UI Preview canvas is unavailable in the granted workspace"))
				return
			}
			if !direct {
				position := slices.IndexFunc(pane.rows, func(row library.Reference) bool { return row.ID == entry.ID })
				if position < 0 {
					complete(context.Canceled)
					return
				}
				pane.selected = position
				pane.entries[entry.ID] = entry
			}
			d.loadPreviewScreen(ctx, pane, entry, false, "", direct, nil, complete)
		})
	}()
}
