package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func (d *Desktop) rememberFileUndo(session *library.Session, receipt library.Receipt) {
	if session != nil && receipt.Path != "" && d.readyWorkspaceSession(session.Workspace.ID) == session {
		d.sessions[session.Workspace.ID].lastUndo = receipt.UndoToken
	}
}

func (d *Desktop) canUndoFile(pane *browser) bool {
	if session := d.paneSession(pane); session != nil && !d.fileOperationUnavailable() {
		return d.sessions[session.Workspace.ID].lastUndo != ""
	}
	return false
}

func (d *Desktop) undoFile(pane *browser) {
	if !d.canUndoFile(pane) {
		return
	}
	session := d.paneSession(pane)
	opened := d.sessions[session.Workspace.ID]
	token := opened.lastUndo
	end, err := session.BeginWork()
	if err != nil {
		d.report(err)
		return
	}
	ctx, cancel := context.WithTimeout(session.Context, 30*time.Minute)
	d.operation = fileOperation{busy: true, cancel: cancel, request: library.FileRequest{Action: library.Undo}}
	d.status = "gasset.explorer.task.kind.file.undo"
	go func() {
		defer end()
		defer cancel()
		receipt, err := d.files.Undo(ctx, session, token)
		d.window.Update(func() {
			d.operation = fileOperation{}
			if d.closing || session.Context.Err() != nil {
				return
			}
			if opened.lastUndo == token && (err == nil || receipt.Path != "" || errors.Is(err, library.ErrUndoUnavailable)) {
				opened.lastUndo = ""
			}
			if err == nil || receipt.Path != "" {
				session.Refresh()
			}
			if err != nil {
				d.report(err)
				return
			}
			d.status = "gasset.explorer.files.completed"
		})
	}()
}
