package automation

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	viewClipboardTool   = "gasset.framework.view.files.clipboard"
	pastePreviewTool    = "gasset.framework.view.files.paste_preview"
	pasteConfirmTool    = "gasset.framework.view.files.paste_confirm"
	pasteCancelTool     = "gasset.framework.view.files.paste_cancel"
	pasteReviewLifetime = 5 * time.Minute
)

type ViewClipboardRequest struct {
	ID       string                    `json:"view_session_id"`
	Action   string                    `json:"action" jsonschema:"read, copy, cut, or clear"`
	Revision uint64                    `json:"revision,omitempty" jsonschema:"current logical view revision for clipboard changes"`
	Source   *library.FileViewAssetRef `json:"source,omitempty"`
}

type ViewClipboardResult struct {
	Revision uint64                 `json:"revision"`
	Action   string                 `json:"action,omitempty"`
	Source   *library.FileViewAsset `json:"source,omitempty"`
}

type PastePreviewRequest struct {
	ID          string                    `json:"view_session_id"`
	Revision    uint64                    `json:"revision"`
	Destination *library.FileViewLocation `json:"destination,omitempty" jsonschema:"uses the logical Files folder when omitted"`
	Source      *library.FileViewAssetRef `json:"source,omitempty" jsonschema:"indexed source for a direct drop; omitted to use the staged clipboard"`
	Action      library.Action            `json:"action,omitempty" jsonschema:"copy or move for a direct drop"`
}

type PastePreviewResult struct {
	ID          string                   `json:"preview_id"`
	Revision    uint64                   `json:"view_revision"`
	Source      library.FileViewAsset    `json:"source"`
	Destination library.FileViewLocation `json:"destination"`
	Action      library.Action           `json:"action"`
	Name        string                   `json:"name"`
	Conflict    bool                     `json:"conflict"`
	Decisions   []string                 `json:"decisions"`
	Expires     time.Time                `json:"expires_at"`
}

type PasteConfirmRequest struct {
	ID        string `json:"view_session_id"`
	Preview   string `json:"preview_id"`
	RequestID string `json:"request_id"`
	Decision  string `json:"decision" jsonschema:"apply, keep_both, or skip"`
}

type PasteResult struct {
	RequestID string           `json:"request_id"`
	State     string           `json:"state"`
	RootID    string           `json:"root_id,omitempty"`
	Receipt   *library.Receipt `json:"receipt,omitempty"`
	Problem   string           `json:"problem,omitempty"`
}

type fileViewClipboardTools struct {
	fileViewScope
	views     *library.ViewSessions
	files     *library.Files
	owner     sdk.OwnerRef
	authorize func(context.Context) error
	admission sync.Mutex
}

func registerFileViewClipboard(server *mcp.Server, views *library.ViewSessions, files *library.Files,
	scope fileViewScope, generation string, authorize func(context.Context) error) {
	tools := &fileViewClipboardTools{
		fileViewScope: scope, views: views, files: files, authorize: authorize,
		owner: sdk.OwnerRef{ProviderID: plugins.ExplorerID, Generation: generation},
	}
	mcp.AddTool(server, &mcp.Tool{Name: viewClipboardTool, Description: "Read, clear, copy, or cut a revision-checked asset in the current logical Files view."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request ViewClipboardRequest) (*mcp.CallToolResult, ViewClipboardResult, error) {
			result, err := tools.clipboard(ctx, request)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: pastePreviewTool, Description: "Review a logical clipboard paste or indexed drop before writing any files."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request PastePreviewRequest) (*mcp.CallToolResult, PastePreviewResult, error) {
			result, err := tools.preview(ctx, request)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: pasteConfirmTool, Description: "Apply, keep both, or skip a reviewed paste. A request ID retrieves its durable outcome."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request PasteConfirmRequest) (*mcp.CallToolResult, PasteResult, error) {
			result, err := tools.confirm(ctx, request)
			return nil, result, err
		})
	type cancelPaste struct {
		ID      string `json:"view_session_id"`
		Preview string `json:"preview_id"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: pasteCancelTool, Description: "Release a paste review without changing files."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request cancelPaste) (*mcp.CallToolResult, map[string]bool, error) {
			if err := authorize(ctx); err != nil {
				return nil, nil, err
			}
			_, err := views.TakeFilePaste(request.ID, request.Preview, tools.owner, nil)
			return nil, map[string]bool{"canceled": err == nil}, err
		})
}

func (tools *fileViewClipboardTools) capture(ctx context.Context, ref library.FileViewAssetRef, action library.Action) (*library.FileViewClipboard, error) {
	entry, err := tools.asset(ctx, ref)
	if err != nil {
		return nil, err
	}
	source, err := tools.session.CaptureIndexedImportSource(ctx, entry)
	if err != nil {
		return nil, err
	}
	return &library.FileViewClipboard{Asset: fileViewAsset(entry), Action: action, Source: source, Owner: tools.owner}, nil
}

func (tools *fileViewClipboardTools) clipboard(ctx context.Context, request ViewClipboardRequest) (ViewClipboardResult, error) {
	if err := tools.authorize(ctx); err != nil {
		return ViewClipboardResult{}, err
	}
	view, clipboard, err := tools.views.ReadFileClipboard(request.ID)
	if err != nil {
		return ViewClipboardResult{}, err
	}
	if request.Action == "read" {
		if request.Source != nil || request.Revision != 0 {
			return ViewClipboardResult{}, errors.New("reading the clipboard only requires the view session")
		}
		return clipboardResult(view, clipboard), nil
	}
	if view.Revision != request.Revision {
		return ViewClipboardResult{}, library.ErrViewRevision
	}
	var next *library.FileViewClipboard
	switch request.Action {
	case "copy", "cut":
		if request.Source == nil && view.Files != nil && view.Files.Selection != nil {
			request.Source = &view.Files.Selection.FileViewAssetRef
		}
		if request.Source == nil {
			return ViewClipboardResult{}, errors.New("choose an indexed clipboard source")
		}
		action := library.Copy
		if request.Action == "cut" {
			action = library.Move
		}
		next, err = tools.capture(ctx, *request.Source, action)
	case "clear":
		if request.Source != nil {
			return ViewClipboardResult{}, errors.New("clearing the clipboard does not use a source")
		}
	default:
		return ViewClipboardResult{}, errors.New("select read, copy, cut, or clear")
	}
	if err == nil {
		err = tools.authorize(ctx)
	}
	if err != nil {
		return ViewClipboardResult{}, err
	}
	view, err = tools.views.SetFileClipboard(request.ID, request.Revision, next)
	return clipboardResult(view, next), err
}

func clipboardResult(view library.LogicalView, clipboard *library.FileViewClipboard) ViewClipboardResult {
	result := ViewClipboardResult{Revision: view.Revision}
	if clipboard != nil {
		result.Source = &clipboard.Asset
		result.Action = "copy"
		if clipboard.Action == library.Move {
			result.Action = "cut"
		}
	}
	return result
}

func (tools *fileViewClipboardTools) preview(ctx context.Context, request PastePreviewRequest) (PastePreviewResult, error) {
	if err := tools.authorize(ctx); err != nil {
		return PastePreviewResult{}, err
	}
	view, clipboard, err := tools.views.ReadFileClipboard(request.ID)
	if err != nil {
		return PastePreviewResult{}, err
	}
	if view.Revision != request.Revision {
		return PastePreviewResult{}, library.ErrViewRevision
	}
	if request.Source != nil {
		if request.Action != library.Copy && request.Action != library.Move {
			return PastePreviewResult{}, errors.New("select copy or move for an indexed drop")
		}
		clipboard, err = tools.capture(ctx, *request.Source, request.Action)
		if err != nil {
			return PastePreviewResult{}, err
		}
	} else if request.Action != "" || clipboard == nil || clipboard.Owner != tools.owner {
		return PastePreviewResult{}, errors.New("copy or cut an asset in this view first")
	}
	folder := request.Destination
	hidden := false
	if view.Files != nil {
		hidden = view.Files.Filters.Hidden
		if folder == nil {
			folder = view.Files.Location
		}
	}
	if folder == nil {
		return PastePreviewResult{}, errors.New("choose a mounted destination")
	}
	if err := tools.folder(ctx, *folder, hidden); err != nil {
		return PastePreviewResult{}, err
	}
	if !tools.permits(folder.RootID, path.Join(folder.Directory, clipboard.Asset.Name)) {
		return PastePreviewResult{}, errors.New("permission_denied")
	}
	destination, err := tools.session.CaptureTransferTarget(ctx, folder.RootID, folder.Directory)
	if err != nil {
		return PastePreviewResult{}, err
	}
	review, err := library.ReviewPaste(ctx, clipboard.Source, destination, clipboard.Action)
	if err != nil {
		return PastePreviewResult{}, err
	}
	draft := library.FileViewPaste{ID: rand.Text(), Owner: tools.owner, Expires: time.Now().Add(pasteReviewLifetime),
		Review: review, FromClipboard: request.Source == nil}
	if err := tools.authorize(ctx); err != nil {
		return PastePreviewResult{}, err
	}
	if err := tools.views.SaveFilePaste(request.ID, request.Revision, draft); err != nil {
		return PastePreviewResult{}, err
	}
	choice := "apply"
	if review.Conflict() {
		choice = "keep_both"
	}
	return PastePreviewResult{ID: draft.ID, Revision: request.Revision + 1, Source: clipboard.Asset, Destination: *folder, Name: review.Name(),
		Action: review.Action(), Conflict: review.Conflict(), Decisions: []string{choice, "skip"}, Expires: draft.Expires}, nil
}

func (tools *fileViewClipboardTools) confirm(ctx context.Context, request PasteConfirmRequest) (PasteResult, error) {
	if err := tools.authorize(ctx); err != nil {
		return PasteResult{}, err
	}
	if request.Decision != "apply" && request.Decision != "keep_both" && request.Decision != "skip" {
		return PasteResult{}, errors.New("select apply, keep_both, or skip")
	}
	key, err := library.CommandPublicationKey(ctx, request.RequestID)
	if err != nil {
		return PasteResult{}, err
	}
	draft, prior, admitted, err := tools.admitPaste(ctx, request)
	if err != nil {
		return PasteResult{}, err
	}
	if !admitted {
		return priorPaste(recoverPasteOutcome(ctx, tools.session, tools.files, prior))
	}
	result := PasteResult{RequestID: request.RequestID, State: "skipped", RootID: draft.Review.Location().RootID}
	if request.Decision != "skip" {
		result = tools.apply(ctx, request, draft, key, result)
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := tools.session.CompleteCommand(save, request.RequestID, "completed", result.Problem, result); err != nil {
		result.Problem = "receipt_save_failed"
	}
	return result, nil
}

func (tools *fileViewClipboardTools) admitPaste(ctx context.Context, request PasteConfirmRequest) (
	library.FileViewPaste, library.CommandReceipt, bool, error) {
	tools.admission.Lock()
	defer tools.admission.Unlock()
	base := library.CommandReceipt{RequestID: request.RequestID, ToolID: pasteConfirmTool,
		ProviderGeneration: tools.owner.Generation}
	// Verify an exact retry using the existing command journal before looking
	// up its view. A completed request may have outlived its preview.
	if existing, err := tools.session.CommandReceipt(ctx, request.RequestID); err == nil {
		base.Target = existing.Target
		prior, _, err := tools.session.AdmitCommand(ctx, base, request)
		return library.FileViewPaste{}, prior, false, err
	} else if !errors.Is(err, library.ErrCommandMissing) {
		return library.FileViewPaste{}, library.CommandReceipt{}, false, err
	}
	draft, err := tools.views.TakeFilePaste(request.ID, request.Preview, tools.owner, func(review library.PasteReview) error {
		if request.Decision == "apply" && review.Conflict() || request.Decision == "keep_both" && !review.Conflict() {
			return errors.New("choose a decision offered by the paste review")
		}
		return nil
	})
	if err != nil {
		return library.FileViewPaste{}, library.CommandReceipt{}, false, err
	}
	base.Target = draft.Review.Location().RootID
	prior, admitted, err := tools.session.AdmitCommand(ctx, base, request)
	return draft, prior, admitted, err
}

func (tools *fileViewClipboardTools) apply(ctx context.Context, request PasteConfirmRequest, draft library.FileViewPaste, key string, result PasteResult) PasteResult {
	location := draft.Review.Location()
	receipt, err := tools.files.PasteReviewed(ctx, draft.Review, request.Decision == "keep_both", key, func() error {
		if err := tools.authorize(ctx); err != nil {
			return err
		}
		_, err := tools.views.Read(request.ID)
		return err
	})
	result.State = "failed"
	if receipt.Path != "" || receipt.OperationID != "" {
		if receipt.Path != "" {
			receipt.Path = path.Join(location.Directory, filepath.Base(receipt.Path))
			result.State = "published"
			tools.views.FinishFilePaste(request.ID, draft)
		}
		result.Receipt = &receipt
		tools.session.Refresh()
	}
	if err == nil {
		result.State = "committed"
	} else if errors.Is(err, library.ErrPastePreview) || errors.Is(err, library.ErrSourceRevision) {
		result.State, result.Problem = "stale", "stale_preview"
	} else {
		result.Problem = transferFailureCode(err)
	}
	return result
}

func recoverPasteOutcome(ctx context.Context, session *library.Session, files *library.Files, outcome library.CommandReceipt) library.CommandReceipt {
	if files == nil || outcome.ToolID != pasteConfirmTool || outcome.State != "unknown" {
		return outcome
	}
	root, ok := mountedRoot(session.Workspace, outcome.Target)
	key, err := library.CommandPublicationKey(ctx, outcome.RequestID)
	if !ok || err != nil {
		return outcome
	}
	receipt, found, err := files.PublicationReceipt(ctx, session, key)
	if !found || err != nil || receipt.Path == "" || receipt.OperationID == "" {
		return outcome
	}
	relative, err := filepath.Rel(root.Path, receipt.Path)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return outcome
	}
	receipt.Path = filepath.ToSlash(relative)
	state, problem := "committed", ""
	if receipt.PublicationPending || receipt.CleanupPending {
		state, problem = "published", "operation_pending"
	}
	outcome.State, outcome.Problem = "completed", problem
	outcome.Result = map[string]any{"request_id": outcome.RequestID, "state": state, "root_id": root.ID, "receipt": receipt}
	if problem != "" {
		outcome.Result["problem"] = problem
	}
	return outcome
}

func priorPaste(prior library.CommandReceipt) (PasteResult, error) {
	result := PasteResult{RequestID: prior.RequestID, State: prior.State, Problem: prior.Problem}
	if prior.State != "completed" {
		return result, nil
	}
	body, err := json.Marshal(prior.Result)
	if err != nil {
		return PasteResult{}, err
	}
	err = json.Unmarshal(body, &result)
	return result, err
}
