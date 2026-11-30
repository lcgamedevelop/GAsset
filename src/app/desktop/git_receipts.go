package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func (d *Desktop) gitRequestPath(client gitproject.Client, repository string) string {
	identity := client.Connection.Identity()
	key := strings.Join([]string{identity.ServerID, identity.AccountID, client.Workspace.ID, repository}, "\x00")
	digest := sha256.Sum256([]byte(key))
	return filepath.Join(d.stateDir, "git-requests", hex.EncodeToString(digest[:]))
}

func (d *Desktop) trackGitRequest(client gitproject.Client, repository, request string) error {
	path := d.gitRequestPath(client, repository)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return library.ReplaceFile(path, func(file *os.File) error {
		_, err := file.WriteString(request)
		return err
	})
}

func (d *Desktop) recentGitOutcome(ctx context.Context, client gitproject.Client, repository string) (sdk.CommitReceipt, string) {
	data, err := os.ReadFile(d.gitRequestPath(client, repository))
	if errors.Is(err, os.ErrNotExist) {
		return sdk.CommitReceipt{}, ""
	}
	if err != nil {
		return sdk.CommitReceipt{}, err.Error()
	}
	return readGitOutcome(ctx, client, string(data))
}

func readGitOutcome(ctx context.Context, client gitproject.Client, id string) (sdk.CommitReceipt, string) {
	receipt := sdk.CommitReceipt{RequestID: id}
	var outcome library.CommandReceipt
	err := client.Connection.CallTool(ctx, "gasset.framework.operation.get", client.Workspace,
		map[string]string{"request_id": id}, &outcome)
	if err != nil {
		return receipt, err.Error()
	}
	if len(outcome.Result) != 0 {
		data, err := json.Marshal(outcome.Result)
		if err == nil && json.Unmarshal(data, &receipt) == nil {
			if receipt.Effects == "failed" && receipt.Diagnostic != "" {
				return receipt, receipt.Diagnostic
			}
			return receipt, outcome.Problem
		}
	}
	if outcome.State == "admitted" || outcome.State == "unknown" || outcome.State == "failed" {
		receipt.Effects = outcome.State
	}
	return receipt, outcome.Problem
}

func (d *Desktop) checkGitReceipt() {
	id := d.git.write.requestID
	if d.git.busy || id == "" {
		return
	}
	d.runGit(10*time.Second, func(ctx context.Context, client gitproject.Client) func() {
		receipt, problem := readGitOutcome(ctx, client, id)
		return func() {
			state := &d.git.write
			state.problem = problem
			if problem == "receipt_missing" {
				state.pending = false
			}
			if receipt.Effects == "failed" {
				state.stale = problem == string(gitproject.ErrVersionConflict) || problem == string(sdk.GitStaleOwner)
			}
			if state.acceptCommitReceipt(receipt, true) {
				d.refreshAfterGitCommit(receipt)
			}
		}
	}, func(err error) { d.git.write.problem = err.Error() })
}
