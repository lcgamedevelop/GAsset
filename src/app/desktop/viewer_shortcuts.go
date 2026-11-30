package desktop

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/shortcuts"
)

func viewerCommands() []shortcuts.Command {
	for _, group := range shortcuts.Groups {
		if group.ID == "viewer" {
			return group.Commands
		}
	}
	return nil
}

func (d *Desktop) previewWebShortcuts() []documents.ViewerShortcut {
	bindings := d.pluginUI.settings.values.Shortcuts
	var result []documents.ViewerShortcut
	for _, command := range viewerCommands() {
		for _, chord := range bindings.Chords(command.ID) {
			if chord.Key == 0 {
				continue
			}
			mods := chord.Modifiers()
			result = append(result, documents.ViewerShortcut{
				Action: command.ID, Code: chord.Code(),
				Meta: mods&ui.Super != 0, Ctrl: mods&ui.Ctrl != 0, Alt: mods&ui.Alt != 0, Shift: mods&ui.Shift != 0,
				PreserveText: chord.EditsText(),
			})
		}
	}
	return result
}

func (d *Desktop) bindViewerShortcuts(c *ui.Context, quick bool) {
	d.prepareFilePreviewTargets()
	if d.terminalFocused(c) {
		return
	}
	for _, command := range viewerCommands() {
		for _, chord := range currentChords(c, command.ID) {
			if chord.Key == 0 || quick && command.ID == "return_to_files" && chord.Matches(0, ui.KeyEscape) {
				continue // The modal owns its standard dismissal and restores focus.
			}
			if !c.FocusTakesText() || !chord.EditsText() {
				c.OnWindowShortcut(chord.Modifiers(), chord.Key, func() { d.runViewerShortcut(command.ID) })
			}
		}
	}
}

func (d *Desktop) runViewerShortcut(id string) {
	preview := &d.preview
	if d.closing || d.pluginUI.show || d.tasks.show || preview.choosingOutput || preview.pngOpen ||
		(!preview.quick && !preview.full) {
		return
	}
	switch id {
	case "return_to_files":
		d.returnFromPreview()
	case "previous_item", "next_item":
		direction := 1
		if id == "previous_item" {
			direction = -1
		}
		if preview.full && preview.renderer == "mermaid" && !preview.followsFileOrder() {
			d.stepDiagram(direction)
		} else {
			d.stepPreview(direction)
		}
	default:
		if preview.ready {
			d.previewViewportShortcut(id)
		}
	}
}

func (preview *previewState) followsFileOrder() bool {
	return preview.pane != nil && preview.returnTo == returnToFiles && preview.markdown == nil
}

type previewFileTargets struct {
	revision string
	cancel   context.CancelFunc
	entries  [2]library.Entry
}

func (preview *previewState) canStepFile(direction int) bool {
	targets := preview.neighbors
	return !preview.loading && targets != nil && targets.revision == preview.revision &&
		(direction == -1 || direction == 1) && targets.entries[(direction+1)/2].ID > 0
}

func (preview *previewState) cancelFileTargets() {
	if preview.neighbors != nil {
		preview.neighbors.cancel()
		preview.neighbors = nil
	}
}

func (d *Desktop) prepareFilePreviewTargets() {
	preview := &d.preview
	pane, session := preview.pane, preview.session
	if !preview.followsFileOrder() || session == nil || session.Catalog == nil || preview.revision == "" ||
		preview.neighbors != nil && preview.neighbors.revision == preview.revision {
		return
	}
	preview.cancelFileTargets()
	visible := pane.previewableFileOrder()
	current := slices.Index(visible, preview.entry.ID)
	if current < 0 {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	navCtx, cancel := context.WithCancel(session.Context)
	targets := &previewFileTargets{revision: preview.revision, cancel: cancel}
	preview.neighbors = targets
	go func() {
		defer end()
		defer cancel()
		entries := [2]library.Entry{
			d.findFilePreviewTarget(navCtx, session, visible[:current], -1),
			d.findFilePreviewTarget(navCtx, session, visible[current+1:], 1),
		}
		d.window.Update(func() {
			if !d.closing && preview.neighbors == targets && preview.revision == targets.revision && d.paneSession(pane) == session {
				targets.entries = entries
			}
		})
	}()
}

func (d *Desktop) findFilePreviewTarget(ctx context.Context, session *library.Session, ids []int64, direction int) library.Entry {
	const batch = 64
	for len(ids) > 0 && ctx.Err() == nil {
		count := min(batch, len(ids))
		from := 0
		if direction < 0 {
			from = len(ids) - count
		}
		candidates := make([]library.Reference, count)
		for index := range candidates {
			candidates[index].ID = ids[from+index]
		}
		entries, err := session.Catalog.Read(ctx, candidates)
		if err != nil {
			break
		}
		if direction < 0 {
			slices.Reverse(candidates)
			ids = ids[:from]
		} else {
			ids = ids[count:]
		}
		for _, candidate := range candidates {
			index := slices.IndexFunc(entries, func(entry library.Entry) bool { return entry.ID == candidate.ID })
			if index >= 0 && d.canPreview(entries[index]) {
				return entries[index]
			}
		}
	}
	return library.Entry{}
}

func (d *Desktop) previewViewportShortcut(id string) {
	if id == "find_in_preview" {
		d.previewAction("find")
		return
	}
	switch {
	case d.preview.full && d.preview.renderer == "mermaid":
		if id == "actual_size" {
			d.report(d.applyDiagramViewport("set_scale", 1, ""))
		} else {
			d.report(d.applyDiagramViewport(id, 0, ""))
		}
	case d.preview.full && d.preview.renderer == "uipreview":
		request := documents.ViewportRequest{Action: id}
		if id == "actual_size" {
			request.Action, request.Scale = "set_scale", 1
		}
		d.report(d.applyArtboardViewport(request))
	default:
		if id == "actual_size" {
			id = "actual"
		}
		d.previewAction(id)
	}
}

func (d *Desktop) returnFromPreview() {
	preview := &d.preview
	if preview.returnTo == returnToFiles && (preview.markdown == nil || !preview.markdown.chooser) {
		d.shortcutFocus.returnTo = preview.pane
	}
	switch {
	case preview.full && preview.renderer == "mermaid":
		d.diagramBack()
	case preview.full && preview.renderer == "uipreview":
		d.closeArtboardPreview()
	default:
		d.closeDocumentPreview()
	}
}
