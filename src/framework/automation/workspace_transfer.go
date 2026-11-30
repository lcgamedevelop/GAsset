package automation

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type WorkspaceFolder struct {
	WorkspaceID string `json:"workspace_id"`
	Generation  string `json:"generation"`
	RootID      string `json:"root_id"`
	Directory   string `json:"directory"`
}

type WorkspaceTransferRequest struct {
	Source      WorkspaceFolder `json:"source"`
	Destination WorkspaceFolder `json:"destination"`
	AssetID     int64           `json:"asset_id"`
	Revision    string          `json:"revision"`
	Action      library.Action  `json:"action"`
	KeepBoth    bool            `json:"keep_both,omitempty"`
	RequestID   string          `json:"request_id"`
}

type WorkspaceTransferResult struct {
	State       string            `json:"state"`
	Path        string            `json:"path,omitempty"`
	OperationID library.UndoToken `json:"operation_id,omitempty"`
	UndoToken   library.UndoToken `json:"undo_token,omitempty"`
	SourceUndo  library.UndoToken `json:"source_undo_token,omitempty"`
	Problem     string            `json:"problem,omitempty"`
	Native      bool              `json:"native,omitempty"`
}

type WorkspaceMoveUndoRequest struct {
	Source      WorkspaceFolder   `json:"source"`
	Destination WorkspaceFolder   `json:"destination"`
	OperationID library.UndoToken `json:"operation_id"`
}

const workspaceTransferTool = "gasset.framework.file.workspace_transfer"

func (h *hostRoutes) registerWorkspaceTransfers(commands *mcp.Server) {
	if h.writes && h.files != nil {
		remoteTool(commands, h.identity, false, workspaceTransferTool,
			"Copy or move a revision-pinned item between two granted workspaces on this host.", h.workspaceTransfer)
		remoteTool(commands, h.identity, false, "gasset.framework.file.workspace_move_undo",
			"Undo a native move with authorization for both workspaces.", h.undoWorkspaceMove)
	}
}

func (h *hostRoutes) bindFolders(ctx context.Context, source, destination WorkspaceFolder, reopen bool) (
	*library.Session, *library.Session, context.Context, func(), error) {
	from, err := h.resolve(ctx, source.WorkspaceID, reopen)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	to, err := h.resolve(ctx, destination.WorkspaceID, reopen)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, value := range []struct {
		folder  WorkspaceFolder
		session *library.Session
	}{{source, from.session}, {destination, to.session}} {
		if !reopen && value.folder.Generation != h.identity.forWorkspace(value.session).generation {
			return nil, nil, nil, nil, library.ErrSourceRevision
		}
		if !permitsRemotePath(value.session.Workspace, h.options.Remote.StateDirectory, value.folder.RootID, value.folder.Directory) {
			return nil, nil, nil, nil, errors.New("permission_denied")
		}
	}
	finishFrom, err := from.session.BeginWork()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	finishTo, err := to.session.BeginWork()
	if err != nil {
		finishFrom()
		return nil, nil, nil, nil, err
	}
	run, cancel := context.WithCancel(ctx)
	stopFrom, stopTo := context.AfterFunc(from.session.Context, cancel), context.AfterFunc(to.session.Context, cancel)
	finish := func() {
		stopFrom()
		stopTo()
		cancel()
		finishTo()
		finishFrom()
	}
	return from.session, to.session, run, finish, nil
}

func (h *hostRoutes) workspaceTransfer(ctx context.Context, req WorkspaceTransferRequest) (WorkspaceTransferResult, error) {
	if req.Source.WorkspaceID == req.Destination.WorkspaceID ||
		(req.Action != library.Copy && req.Action != library.Move) || req.AssetID <= 0 || req.Revision == "" {
		return WorkspaceTransferResult{}, errors.New("invalid_request")
	}
	from, to, run, finish, err := h.bindFolders(ctx, req.Source, req.Destination, false)
	if err != nil {
		return WorkspaceTransferResult{}, err
	}
	defer finish()
	record := library.CommandReceipt{RequestID: req.RequestID, ToolID: workspaceTransferTool, Target: req.Destination.WorkspaceID}
	// Look up a completed publication before checking the original file. A
	// successful move legitimately removed it.
	if _, err := to.CommandReceipt(run, req.RequestID); err == nil {
		prior, _, err := to.AdmitCommand(run, record, req)
		if err != nil {
			return WorkspaceTransferResult{}, err
		}
		return workspaceTransferOutcome(prior)
	} else if !errors.Is(err, library.ErrCommandMissing) {
		return WorkspaceTransferResult{}, err
	}
	entry, err := from.Catalog.Find(run, req.AssetID)
	state := h.options.Remote.StateDirectory
	if err != nil || entry.RootID != req.Source.RootID || revisionOf(entry) != req.Revision || entry.Symlink ||
		entry.Relative != path.Join(req.Source.Directory, entry.Name) ||
		!permitsRemoteMutation(from.Workspace, state, entry) ||
		!permitsRemotePath(to.Workspace, state, req.Destination.RootID, path.Join(req.Destination.Directory, entry.Name)) {
		return WorkspaceTransferResult{}, library.ErrSourceRevision
	}
	source, err := from.CaptureIndexedImportSource(run, entry)
	if err != nil {
		return WorkspaceTransferResult{}, err
	}
	target, err := to.CaptureTransferTarget(run, req.Destination.RootID, req.Destination.Directory)
	if err != nil {
		return WorkspaceTransferResult{}, err
	}
	run, cancelTask := context.WithCancel(run)
	defer cancelTask()
	task := to.StartTask(run, tasks.Spec{
		Kind: "file." + string(req.Action), Phase: "preparing", Target: entry.Name, SourceWorkspace: from.Workspace.ID,
	}, cancelTask)
	defer task.Finish()
	run = tasks.Within(run, task)
	proof, err := source.TransferProof(run)
	if err != nil {
		return WorkspaceTransferResult{}, err
	}
	prior, admitted, err := to.AdmitCommand(run, record, req)
	if err != nil || !admitted {
		if err != nil {
			return WorkspaceTransferResult{}, err
		}
		return workspaceTransferOutcome(prior)
	}
	task.Update("applying", 0, 0)
	result := h.publishWorkspaceTransfer(run, req, source, target, proof)
	save, cancel := context.WithTimeout(context.WithoutCancel(run), 5*time.Second)
	defer cancel()
	if err := to.CompleteCommand(save, req.RequestID, "completed", result.Problem, result); err != nil && result.Problem == "" {
		result.Problem = "storage_error"
	}
	if result.Path != "" {
		to.Refresh()
	}
	if result.SourceUndo != "" || result.Native {
		from.Refresh()
	}
	return result, nil
}

func (h *hostRoutes) publishWorkspaceTransfer(ctx context.Context, req WorkspaceTransferRequest,
	source library.ImportSource, target library.ImportTarget, proof string) WorkspaceTransferResult {
	result := WorkspaceTransferResult{State: "failed"}
	key := "workspace-transfer:" + h.identity.account + ":" + req.RequestID
	if req.Action == library.Move {
		moved, err := h.files.MoveWorkspaceSelection(ctx, source, target, req.KeepBoth, proof, key)
		if !library.IsCrossVolumeMove(err) {
			if moved.Path == "" {
				result.Problem = transferFailureCode(err)
				return result
			}
			result.State, result.Native = "moved", true
			result.Path, result.OperationID, result.UndoToken = path.Join(req.Destination.Directory, filepath.Base(moved.Path)), moved.OperationID, moved.UndoToken
			if err != nil {
				result.Problem = "storage_error"
			}
			return result
		}
	}
	copied, err := h.files.ImportVerified(ctx, source, target, req.KeepBoth, proof, key)
	if copied.Path == "" || copied.OperationID == "" {
		result.Problem = transferFailureCode(err)
		return result
	}
	result.Path = path.Join(req.Destination.Directory, filepath.Base(copied.Path))
	result.OperationID, result.UndoToken, result.State = copied.OperationID, copied.UndoToken, "copied"
	if err != nil {
		result.Problem = "storage_error"
	}
	if req.Action != library.Move {
		return result
	}
	result.State = "cleanup_pending"
	if err != nil {
		return result
	}
	removed, err := h.files.RetireAfterPublication(ctx, source, target, copied, proof)
	if err != nil || removed.UndoToken == "" {
		result.Problem = transferFailureCode(err)
	}
	if removed.UndoToken != "" {
		result.SourceUndo = removed.UndoToken
		result.State = "moved"
	}
	return result
}

func (h *hostRoutes) undoWorkspaceMove(ctx context.Context, req WorkspaceMoveUndoRequest) (library.Receipt, error) {
	from, to, run, finish, err := h.bindFolders(ctx, req.Source, req.Destination, false)
	if err != nil {
		return library.Receipt{}, err
	}
	defer finish()
	source, err := from.CaptureTransferTarget(run, req.Source.RootID, req.Source.Directory)
	if err != nil {
		return library.Receipt{}, err
	}
	destination, err := to.CaptureTransferTarget(run, req.Destination.RootID, req.Destination.Directory)
	if err != nil {
		return library.Receipt{}, err
	}
	run, cancelTask := context.WithCancel(run)
	defer cancelTask()
	task := from.StartTask(run, tasks.Spec{Kind: "file.undo", Phase: "applying", SourceWorkspace: to.Workspace.ID}, cancelTask)
	defer task.Finish()
	receipt, err := h.files.UndoWorkspaceMove(run, source, destination, req.OperationID)
	if receipt.Path != "" {
		from.Refresh()
		to.Refresh()
	}
	// The public receipt is relative to the workspace restored by this action.
	if receipt.Path != "" {
		for _, workspace := range []library.Workspace{from.Workspace, to.Workspace} {
			for _, root := range workspace.Roots {
				if relative, e := filepath.Rel(root.Path, receipt.Path); e == nil && filepath.IsLocal(relative) {
					receipt.Path = filepath.ToSlash(relative)
					return receipt, err
				}
			}
		}
	}
	return receipt, err
}

func workspaceTransferOutcome(prior library.CommandReceipt) (WorkspaceTransferResult, error) {
	if prior.State != "completed" {
		return WorkspaceTransferResult{State: prior.State, Problem: prior.Problem}, nil
	}
	data, err := json.Marshal(prior.Result)
	if err != nil {
		return WorkspaceTransferResult{}, err
	}
	var result WorkspaceTransferResult
	err = json.Unmarshal(data, &result)
	return result, err
}

func transferFailureCode(err error) string {
	switch {
	case errors.Is(err, library.ErrConflict):
		return "already_exists"
	case errors.Is(err, library.ErrSourceRevision):
		return "stale_handle"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "operation_failed"
	}
}
