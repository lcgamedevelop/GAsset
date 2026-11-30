package desktop

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type fileOperation struct {
	open          bool
	busy          bool
	conflict      bool
	sourceChanged bool
	input         string
	err           string
	request       library.FileRequest
	session       *library.Session
	destination   *library.Session
	cancel        context.CancelFunc
}

func (d *Desktop) beginFileAction(pane *browser, action library.Action, entry library.Entry) {
	session := d.paneSession(pane)
	if session == nil || d.fileOperationUnavailable() || action != library.NewFolder && entry.ID < 0 {
		return
	}
	root, hasSource := d.paneRoot(pane, entry.RootID)
	if action != library.NewFolder && !hasSource {
		return
	}
	destination := pane
	if action == library.Copy || action == library.Move {
		destination = d.otherFilePane(pane)
		if destination == nil {
			return
		}
	}
	destinationSession := d.paneSession(destination)
	destinationRoot, ok := d.paneRoot(destination, destination.place.RootID)
	if destinationSession == nil || !ok {
		return
	}
	undoSession := session
	if destinationSession != session {
		// Both roots were captured from live panes. The direct transfer can
		// span workspaces, while a workspace undo token must have one owner.
		undoSession = nil
	}
	d.operation = fileOperation{
		open: action != library.Delete, input: entry.Name, session: session, destination: destinationSession,
		request: library.FileRequest{
			Action: action, Session: undoSession, SourceRoot: root, Source: entry,
			DestinationRoot: destinationRoot, Directory: destination.place.Directory,
		},
	}
	if action == library.Delete {
		d.prepareFileDeletion(pane, session, entry)
	}
}

func (d *Desktop) prepareFileDeletion(pane *browser, session *library.Session, entry library.Entry) {
	end, err := session.BeginWork()
	if err != nil {
		d.report(err)
		return
	}
	place := pane.place
	d.operation.busy = true
	live := session.StartTask(session.Context, tasks.Spec{Kind: "file.plan", Target: entry.Name, Phase: "preparing"}, nil)
	go func() {
		defer end()
		defer live.Finish()
		selection, err := session.CaptureIndexedImportSource(session.Context, entry)
		d.window.Update(func() {
			op := &d.operation
			op.busy = false
			if d.closing || d.paneSession(pane) != session || pane.place != place {
				*op = fileOperation{}
				return
			}
			if err != nil {
				d.report(err)
				session.Refresh()
				return
			}
			op.request.SourceSelection = selection
			if d.pluginUI.settings.values.ConfirmTrash {
				op.open = true
			} else {
				d.executeFileAction(false)
			}
		})
	}()
}

func actionLabelKey(action library.Action) string {
	switch action {
	case library.NewFolder:
		return "gasset.explorer.file.create"
	case library.Rename:
		return "gasset.explorer.file.rename"
	case library.Delete:
		return "gasset.explorer.file.delete"
	case library.Copy:
		return "gasset.explorer.file.copy_to_pane"
	case library.Move:
		return "gasset.explorer.file.move_to_pane"
	case library.Undo:
		return "gasset.explorer.task.kind.file.undo"
	default:
		return "gasset.explorer.file.action"
	}
}

func (d *Desktop) operationDialog(c *ui.Context) {
	op := &d.operation
	closeDialog := func() {
		if op.cancel != nil {
			op.cancel()
		}
		op.open = false
	}
	modal := ui.DialogBase(c.Key("file-operation"), &op.open, func(backdrop, panel ui.Element) {
		width, height := c.Size()
		colors := paletteColors(c)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.33))
		panel.Width(460).MaxWidth(max(width-40, 0)).MaxHeight(max(height-40, 0)).
			Padding(17, 22, 22, 22).Gap(21).Radius(5).Background(colors.raised).
			Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.19)).
			OnShortcut(0, ui.KeyEscape, closeDialog)
		title := surfaceLabel(c.Locale(), actionLabelKey(op.request.Action))
		if op.sourceChanged {
			title = filesLabel(c, "source.changed")
		}
		ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontWeight(600).FontSize(16).Grow(1)
			d.settingsActionIcon(c.Key("close-file-operation"), "close", appLabel(c, "modal.close")).
				Size(28, 24).OnClick(closeDialog)
		})
		switch op.request.Action {
		case library.NewFolder, library.Rename:
			ui.TextInput(c.Key("file-operation-name"), &op.input).Label(filesLabel(c, "column.name")).FillWidth()
		case library.Delete:
			ui.Text(c, op.request.Source.Name).Wrap()
			source := filepath.Join(op.request.SourceRoot.Path, filepath.FromSlash(op.request.Source.Relative))
			ui.Text(c, source).TextColor(colors.muted).Wrap()
			hint := "file.delete_hint"
			if op.sourceChanged {
				hint = "source.changed_hint"
			}
			ui.Text(c, filesLabel(c, hint)).TextColor(colors.muted).Wrap()
		default:
			destination := filepath.Join(op.request.DestinationRoot.Path, filepath.FromSlash(op.request.Directory))
			ui.Text(c, op.request.Source.Name).Bold().SingleLine()
			ui.Text(c, destination).Wrap()
		}
		if op.err != "" && !op.sourceChanged {
			ui.Text(c, op.err).TextColor(c.Theme().Danger).Wrap()
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			if op.request.Action == library.Delete {
				cancel := "cancel"
				if op.sourceChanged {
					cancel = "source.back_to_files"
				}
				shellRow(c.Key("cancel-file-operation"), filesLabel(c, cancel), nil, false).
					Height(28).Padding(0, 10).OnClick(closeDialog)
				if !op.sourceChanged {
					shellRow(c.Key("confirm-file-operation"), title, nil, false).
						Height(28).Padding(0, 10).Disabled(op.busy).OnClick(func() { d.executeFileAction(false) })
				}
				return
			}
			ui.Button(c.Key("cancel-file-operation"), filesLabel(c, "cancel")).OnClick(closeDialog)
			if op.conflict && (op.request.Action == library.Copy || op.request.Action == library.Move) {
				ui.PrimaryButton(c, filesLabel(c, "option.keep_both")).Disabled(op.busy).OnClick(func() { d.executeFileAction(true) })
				return
			}
			if op.request.Action == library.NewFolder || op.request.Action == library.Rename {
				title = filesLabel(c, "save")
			}
			ui.PrimaryButton(c.Key("confirm-file-operation"), title).Disabled(op.busy).OnClick(func() { d.executeFileAction(false) })
		})
	})
	if modal.Dismissed() {
		closeDialog()
	}
}

func (d *Desktop) executeFileAction(keepBoth bool) {
	op := &d.operation
	if op.session == nil || op.busy || op.sourceChanged || op.session.Context.Err() != nil {
		return
	}
	request, session, destination := op.request, op.session, op.destination
	end, err := session.BeginWork()
	if err != nil {
		d.report(err)
		return
	}
	var endDestination func()
	if destination != session {
		endDestination, err = destination.BeginWork()
		if err != nil {
			end()
			d.report(err)
			return
		}
	}
	request.Name, request.KeepBoth = op.input, keepBoth
	ctx, cancel := context.WithTimeout(session.Context, 30*time.Minute)
	op.cancel, op.busy, op.err = cancel, true, ""
	d.status = ""
	var live *tasks.Task
	if request.Session == nil {
		live = destination.StartTask(ctx, tasks.Spec{Kind: "file." + string(request.Action), Target: request.Source.Name, Phase: "applying"}, cancel)
		ctx = tasks.Within(ctx, live)
	}
	go func() {
		defer cancel()
		defer end()
		defer live.Finish()
		if endDestination != nil {
			defer endDestination()
			stop := context.AfterFunc(destination.Context, cancel)
			defer stop()
		}
		result, err := d.files.Execute(ctx, request)
		d.window.Update(func() {
			op.busy, op.cancel = false, nil
			if session.Context.Err() != nil || destination.Context.Err() != nil || d.closing {
				op.open = false
				return
			}
			if err == nil || result.Path != "" {
				op.open = false
				if request.Session == nil {
					result.UndoToken = ""
				}
				d.rememberFileUndo(destination, result)
				session.Refresh()
				if destination != session {
					destination.Refresh()
				}
				if err == nil {
					d.status = "gasset.explorer.files.completed"
				} else {
					d.report(err)
				}
			} else {
				op.err = err.Error()
				op.conflict = errors.Is(err, library.ErrConflict)
				if request.Action == library.Delete &&
					(errors.Is(err, library.ErrSourceRevision) || errors.Is(err, fs.ErrNotExist)) {
					op.sourceChanged = true
					session.Refresh()
				}
				if !op.open {
					d.report(err)
				}
			}
		})
	}()
}
