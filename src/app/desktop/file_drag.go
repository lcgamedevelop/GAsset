package desktop

import (
	"context"
	"path"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type fileDragSource struct {
	pane    *browser
	session *library.Session
	entry   library.Entry
}

func (d *Desktop) fileDragValue(pane *browser, entry library.Entry) any {
	session := d.paneSession(pane)
	if session == nil || entry.ID <= 0 || d.fileOperationUnavailable() {
		return nil
	}
	return fileDragSource{pane: pane, session: session, entry: entry}
}

func (d *Desktop) draggableFile(element ui.Element, pane *browser, entry library.Entry) {
	// MyGo retains the drag value across builds. Keep the displayed revision
	// once the gesture starts, even if an indexing result updates this tile.
	value := ui.Local(element, "file-drag", func() any { return nil })
	if !element.Dragging() {
		*value = d.fileDragValue(pane, entry)
	}
	element.Drag(*value)
}

func fileDragAction(source, target *library.Session, behavior preferences.InternalDropAction, mods ui.Modifiers) library.Action {
	toggle := mods&(ui.Alt|ui.Ctrl) != 0
	if source != target || (behavior == preferences.CopyOnInternalDrop) != toggle {
		return library.Copy
	}
	return library.Move
}

func (d *Desktop) acceptsFileDrag(source fileDragSource, targetSession *library.Session,
	view library.ViewState, target library.Entry) bool {
	if d.paneSession(source.pane) != source.session {
		return false
	}
	if source.session == targetSession && target.ID == source.entry.ID {
		return false
	}
	root, directory := view.RootID, view.Directory
	if target.ID != 0 {
		if target.RootID == "" {
			return true // A virtualized row may only have its persistent catalog ID.
		}
		root, directory = target.RootID, target.Relative
	}
	return source.session != targetSession || root != source.entry.RootID ||
		path.Clean(directory) != path.Dir(source.entry.Relative)
}

func (d *Desktop) beginFileDrag(source fileDragSource, pane *browser, session *library.Session,
	view library.ViewState, row library.Entry, action library.Action) {
	if d.paneSession(pane) != session || pane.place != view || d.fileOperationUnavailable() ||
		!d.acceptsFileDrag(source, session, view, row) {
		return
	}
	state := d.startFileImport(pane, session)
	state.sourceSession, state.action = source.session, action
	d.runFileImport(state, false, func() fileImportResult {
		ctx := state.ctx
		if err := ctx.Err(); err != nil {
			return fileImportResult{err: err}
		}
		target, err := session.CaptureImportTarget(ctx, view, row)
		if err != nil {
			return fileImportResult{err: err}
		}
		asset, err := source.session.CaptureIndexedImportSource(ctx, source.entry)
		if err != nil {
			return fileImportResult{err: err}
		}
		return fileImportResult{target: target, sources: []library.ImportSource{asset}, action: action}
	})
}

func beginFileTransfer(ctx context.Context, cancel context.CancelFunc, source, target *library.Session) (func(), error) {
	endTarget, err := target.BeginWork()
	if err != nil {
		return nil, err
	}
	if source == nil || source == target {
		return endTarget, nil
	}
	endSource, err := source.BeginWork()
	if err != nil {
		endTarget()
		return nil, err
	}
	stop := context.AfterFunc(source.Context, cancel)
	if err := ctx.Err(); err != nil {
		stop()
		endSource()
		endTarget()
		return nil, err
	}
	return func() {
		stop()
		endSource()
		endTarget()
	}, nil
}
