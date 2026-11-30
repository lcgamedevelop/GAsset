package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type fileClipboard struct {
	session    *library.Session
	source     library.ImportSource
	generation string
	cut        bool
}

var errClipboardForeignCut = errors.New("cut can only be pasted in its original workspace")

func (d *Desktop) stageFileClipboard(ctx context.Context, session *library.Session, entry library.Entry, cut bool, complete func(error)) {
	if d.providers == nil || session == nil || entry.ID <= 0 || d.fileOperationUnavailable() {
		complete(errors.New("select an available indexed file or folder"))
		return
	}
	generation := d.providers.ExplorerGeneration()
	if generation == "" {
		complete(errors.New("Resource explorer is disabled"))
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		complete(err)
		return
	}
	d.clipboardRevision++
	revision := d.clipboardRevision
	go func() {
		defer end()
		source, err := session.CaptureIndexedImportSource(ctx, entry)
		d.window.Update(func() {
			if err == nil {
				err = errors.Join(ctx.Err(), session.Context.Err())
			}
			if err == nil && (d.closing || revision != d.clipboardRevision || d.providers.ExplorerGeneration() != generation) {
				err = errors.New("the file clipboard request was superseded")
			}
			if err == nil {
				d.fileClipboard = &fileClipboard{session: session, source: source, generation: generation, cut: cut}
				d.status = "gasset.explorer.file.ready_paste"
			}
			complete(err)
		})
	}()
}

func (d *Desktop) fileClipboardFromAutomation(ctx context.Context, session *library.Session, generation string,
	action automation.FileClipboardAction, entry library.Entry) error {
	reply := make(chan error, 1)
	d.window.Update(func() {
		if err := ctx.Err(); err != nil {
			reply <- err
			return
		}
		if d.closing || d.readyWorkspaceSession(session.Workspace.ID) != session || d.providers.ExplorerGeneration() != generation {
			reply <- errors.New("the file clipboard scope is no longer available")
			return
		}
		if action == automation.ClipboardPaste {
			pane := d.browser()
			if d.paneSession(pane) != session || d.fileClipboard == nil || d.fileClipboard.session != session {
				reply <- errors.New("paste requires a clipboard source and a focused pane in the granted workspace")
				return
			}
			reply <- d.pasteFileClipboard(pane)
			return
		}
		d.stageFileClipboard(ctx, session, entry, action == automation.ClipboardCut, func(err error) { reply <- err })
	})
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-session.Context.Done():
		return session.Context.Err()
	}
}

func (d *Desktop) canPasteIntoPane(pane *browser) bool {
	if pane == nil || pane.kind != "" || pane.allRoots || d.fileOperationUnavailable() {
		return false
	}
	_, available := d.paneRoot(pane, pane.place.RootID)
	return available
}

func (d *Desktop) canPasteFile(pane *browser) bool {
	clipboard := d.fileClipboard
	return clipboard != nil && clipboard.session.Context.Err() == nil &&
		d.providers.ExplorerGeneration() == clipboard.generation && d.canPasteIntoPane(pane)
}

func (d *Desktop) pasteFileClipboard(pane *browser) error {
	if !d.canPasteFile(pane) {
		return errors.New("select a mounted destination and copy or cut a file first")
	}
	clipboard, target, view := d.fileClipboard, d.paneSession(pane), pane.place
	if clipboard.cut && clipboard.session != target {
		return errClipboardForeignCut
	}
	state := d.startFileImport(pane, target)
	state.sourceSession, state.clipboard, state.action = clipboard.session, clipboard, library.Copy
	if clipboard.cut {
		state.action = library.Move
	}
	d.runFileImport(state, false, func() fileImportResult {
		destination, err := target.CaptureImportTarget(state.ctx, view, library.Entry{})
		return fileImportResult{target: destination, sources: []library.ImportSource{clipboard.source}, action: state.action, err: err}
	})
	return nil
}

func (d *Desktop) reportClipboardError(err error) {
	if err != nil && !d.closing {
		if errors.Is(err, errClipboardForeignCut) {
			d.status = "gasset.explorer.file.cut_outside_workspace"
			return
		}
		d.report(err)
	}
}
