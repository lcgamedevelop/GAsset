package gitproject

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func (p Projects) SetStaged(ctx context.Context, id, file string, staged bool) (sdk.RepositoryStatus, error) {
	action := "unstage"
	if staged {
		action = "stage"
	}
	var status sdk.RepositoryStatus
	err := p.write(ctx, id, action, sdk.RepositoryRequest{File: file}, &status)
	return status, err
}

func (p Projects) PrepareCommit(ctx context.Context, id string) (sdk.CommitReview, error) {
	var review sdk.CommitReview
	err := p.call(ctx, id, "prepare_commit", sdk.RepositoryRequest{}, &review)
	if err == nil {
		review.Revision = p.Session.Generation + ":" + p.Generation + ":" + review.Revision
	}
	return review, err
}

func (p Projects) Commit(ctx context.Context, id, revision, message string) (sdk.CommitReceipt, error) {
	var receipt sdk.CommitReceipt
	err := p.write(ctx, id, "commit", sdk.RepositoryRequest{Revision: revision, Message: message}, &receipt)
	return receipt, err
}

func (p Projects) CommitCommand(ctx context.Context, requestID, id, revision, message string) (sdk.CommitReceipt, error) {
	if err := p.ready(ctx); err != nil {
		return sdk.CommitReceipt{}, err
	}
	prefix := p.Session.Generation + ":" + p.Generation + ":"
	workerRevision, valid := strings.CutPrefix(revision, prefix)
	if !valid {
		return sdk.CommitReceipt{}, sdk.GitStaleOwner
	}
	record := library.CommandReceipt{RequestID: requestID, ToolID: toolPrefix + "commit", Target: id,
		ProviderGeneration: p.Generation}
	prior, admitted, err := p.Session.AdmitCommand(ctx, record, []string{id, revision, message})
	if err != nil {
		return sdk.CommitReceipt{}, err
	}
	if !admitted {
		var receipt sdk.CommitReceipt
		if len(prior.Result) != 0 {
			data, err := json.Marshal(prior.Result)
			if err != nil {
				return receipt, err
			}
			err = json.Unmarshal(data, &receipt)
			return receipt, err
		}
		if prior.State == "failed" {
			return receipt, sdk.GitError(prior.Problem)
		}
		return sdk.CommitReceipt{RequestID: requestID, Effects: prior.State}, nil
	}

	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 75*time.Second)
	defer cancel()
	receipt, err := p.Commit(run, id, workerRevision, message)
	receipt.RequestID = requestID
	recordCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	state, problem := "completed", ""
	if err != nil {
		switch err.Error() {
		case string(ErrVersionConflict), string(ErrInvalidPath), string(ErrProviderClosed),
			string(ErrPermission), string(ErrMissing), string(ErrNotRepository):
			state, problem = "failed", err.Error()
		default:
			state, problem = "unknown", "operation_interrupted"
			receipt.Effects = "unknown"
		}
	}
	var result any
	if state != "failed" {
		result = receipt
	}
	if saveErr := p.Session.CompleteCommand(recordCtx, requestID, state, problem, result); saveErr != nil {
		return sdk.CommitReceipt{RequestID: requestID, Effects: "unknown"}, nil
	}
	if state == "unknown" {
		return receipt, nil
	}
	return receipt, err
}

func (p Projects) write(ctx context.Context, id, action string, request sdk.RepositoryRequest, output any) error {
	if p.Files == nil {
		return ErrProviderClosed
	}
	return p.Files.WithSourceWrite(ctx, func() error {
		return p.callWithPublication(ctx, id, action, request, output, true)
	})
}
