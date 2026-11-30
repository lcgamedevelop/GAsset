package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type fileImport struct {
	session       *library.Session
	sourceSession *library.Session
	clipboard     *fileClipboard
	action        library.Action
	ctx           context.Context
	cancel        context.CancelFunc
	target        library.ImportTarget
	sources       []library.ImportSource
	next          int
	committed     int
	skipped       int
	policy        preferences.ConflictPolicy
	busy          bool
	conflict      bool
}

type fileImportResult struct {
	task     *tasks.Task
	action   library.Action
	paste    bool
	target   library.ImportTarget
	sources  []library.ImportSource
	receipts []library.Receipt
	next     int
	skipped  int
	conflict bool
	err      error
}

func (d *Desktop) fileDrop(c *ui.Context, element ui.Element, pane *browser, target library.Entry) {
	session := d.paneSession(pane)
	if d.fileOperationUnavailable() || target.ID < 0 ||
		session == nil || target.ID == 0 && (pane.allRoots || pane.kind != "") {
		return
	}
	view := pane.place
	behavior := d.pluginUI.settings.values.InternalDrop
	current, dragging := ui.DragOver[fileDragSource](element)
	if dragging && d.acceptsFileDrag(current, session, view, target) || element.FileDragOver() {
		color := paletteColors(c).hover
		if target.ID != 0 {
			color = paletteColors(c).selected
		}
		element.Background(color)
		pane.dropActive = true
		pane.dropAction = library.Copy
		if dragging {
			pane.dropAction = fileDragAction(current.session, session, behavior, c.Modifiers())
		}
		if target.ID != 0 {
			pane.dropDestination = target.Name
		}
	}
	if source, dropped := ui.Drop[fileDragSource](element); dropped {
		action := fileDragAction(source.session, session, behavior, c.Modifiers())
		d.window.Update(func() { d.beginFileDrag(source, pane, session, view, target, action) })
		return
	}
	if paths := element.DroppedFiles(); len(paths) > 0 {
		paths := slices.Clone(paths)
		d.window.Update(func() { d.beginFileImport(pane, session, view, target, paths) })
	}
}

func (d *Desktop) fileOperationUnavailable() bool {
	return d.closing || d.fileImport != nil || d.operation.open || d.operation.busy
}

func (d *Desktop) beginFileImport(pane *browser, session *library.Session, view library.ViewState,
	row library.Entry, paths []string) {
	if d.paneSession(pane) != session || pane.place != view || d.fileOperationUnavailable() {
		return
	}
	state := d.startFileImport(pane, session)
	d.runFileImport(state, false, func() fileImportResult {
		ctx := state.ctx
		target, err := session.CaptureImportTarget(ctx, view, row)
		if err != nil {
			return fileImportResult{err: err}
		}
		sources := make([]library.ImportSource, 0, len(paths))
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return fileImportResult{err: err}
			}
			source, err := library.CaptureImportSource(path)
			if err != nil {
				return fileImportResult{err: err}
			}
			sources = append(sources, source)
		}
		return fileImportResult{target: target, sources: sources}
	})
}

func (d *Desktop) startFileImport(pane *browser, session *library.Session) *fileImport {
	ctx, cancel := context.WithTimeout(session.Context, 30*time.Minute)
	state := &fileImport{session: session, ctx: ctx, cancel: cancel, policy: d.pluginUI.settings.values.NameConflict}
	d.fileImport = state
	d.focusFilePane(pane)
	return state
}

func (d *Desktop) runFileImport(state *fileImport, keepFirst bool, prepare func() fileImportResult) {
	end, err := beginFileTransfer(state.ctx, state.cancel, state.sourceSession, state.session)
	if err != nil {
		d.finishFileImport(state)
		d.report(err)
		return
	}
	kind := "file.import"
	if state.action != "" {
		kind = "file." + string(state.action)
	}
	d.status = "gasset.explorer.files.working"
	state.busy, state.conflict = true, false
	initial := fileImportResult{target: state.target, sources: state.sources, next: state.next, action: state.action}
	ctx, policy, files := state.ctx, state.policy, d.files
	live := state.session.StartTask(ctx, tasks.Spec{Kind: kind, Phase: "preparing", Unit: "items"}, state.cancel)
	ctx = tasks.Within(ctx, live)
	go func() {
		defer end()
		defer live.Finish()
		result := initial
		if prepare != nil {
			result = prepare()
		}
		result.task = live
		result.paste = state.clipboard != nil
		if result.err == nil {
			copyImportBatch(ctx, files, &result, policy, keepFirst)
		}
		d.window.Update(func() {
			if d.fileImport != state {
				return
			}
			if len(result.receipts) != 0 {
				state.session.Refresh()
				if state.clipboard != nil && state.clipboard.cut && d.fileClipboard == state.clipboard {
					d.fileClipboard = nil
				}
			}
			if d.closing {
				d.finishFileImport(state)
				return
			}
			for _, receipt := range result.receipts {
				d.rememberFileUndo(state.session, receipt)
			}
			state.target, state.sources, state.next = result.target, result.sources, result.next
			state.committed += len(result.receipts)
			state.skipped += result.skipped
			state.busy, state.conflict = false, result.conflict
			if result.conflict {
				d.status = ""
				return
			}
			d.finishFileImport(state)
			if result.err != nil {
				d.report(result.err)
			} else if state.committed == 0 && state.skipped != 0 {
				d.status = "gasset.explorer.files.skipped"
			} else {
				d.status = "gasset.explorer.files.completed"
			}
		})
	}()
}

func copyImportBatch(ctx context.Context, files *library.Files, result *fileImportResult,
	policy preferences.ConflictPolicy, keepFirst bool) {
	result.task.Update("applying", int64(result.next), int64(len(result.sources)))
	for result.next < len(result.sources) {
		source := result.sources[result.next]
		keepBoth := policy == preferences.KeepBothConflicts || keepFirst
		var receipt library.Receipt
		var err error
		if result.paste {
			receipt, err = files.PasteSelection(ctx, source, result.target, result.action, keepBoth)
		} else if result.action == "" {
			receipt, err = files.Import(ctx, source, result.target, keepBoth)
		} else {
			receipt, err = files.TransferSelection(ctx, source, result.target, result.action, keepBoth)
		}
		if receipt.Path != "" {
			result.receipts = append(result.receipts, receipt)
		}
		if receipt.Path == "" && errors.Is(err, library.ErrConflict) {
			if policy != preferences.SkipConflicts {
				result.conflict = true
				return
			}
			result.skipped++
		} else if err != nil {
			result.err = err
			return
		}
		result.next++
		result.task.Update("applying", int64(result.next), int64(len(result.sources)))
		keepFirst = false
	}
}

func (d *Desktop) finishFileImport(state *fileImport) {
	state.cancel()
	d.fileImport = nil
}

func (d *Desktop) fileImportDialog(c *ui.Context) {
	state := d.fileImport
	if state == nil || !state.conflict {
		return
	}
	if state.ctx.Err() != nil {
		d.finishFileImport(state)
		return
	}
	modal := ui.Modal(c.Key("file-import-conflict"), &state.conflict, func() {
		ui.Column(c).Width(420).Padding(16).Gap(10).Children(func() {
			ui.Text(c, filesLabel(c, "conflict.title")).FontSize(15).Bold()
			ui.Text(c, state.sources[state.next].Name()).Wrap()
			ui.Text(c, state.target.Path()).TextColor(c.Theme().TextMuted).Wrap()
			ui.Text(c, filesLabel(c, "conflict.description")).TextColor(c.Theme().TextMuted).Wrap()
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				ui.Button(c, filesLabel(c, "option.skip")).OnClick(func() {
					state.next++
					state.skipped++
					d.runFileImport(state, false, nil)
				})
				ui.Button(c, filesLabel(c, "option.keep_both")).OnClick(func() { d.runFileImport(state, true, nil) })
				ui.Button(c, filesLabel(c, "cancel")).OnClick(func() { d.finishFileImport(state) })
			})
		})
	})
	if modal.Dismissed() || !state.conflict && !state.busy {
		d.finishFileImport(state)
	}
}

func (d *Desktop) fileDropDescription(c *ui.Context, pane *browser) string {
	destination := pane.dropDestination
	if destination == "" {
		root, _ := d.paneRoot(pane, pane.place.RootID)
		destination = filepath.Base(filepath.Join(root.Path, filepath.FromSlash(pane.place.Directory)))
	}
	verb := "drag.copy_to"
	if pane.dropAction == library.Move {
		verb = "drag.move_to"
	}
	return filesLabel(c, verb) + " " + destination
}
