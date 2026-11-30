package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

const commandJournalNamespace = "gasset.framework.operations"

var (
	ErrCommandConflict = errors.New("request_conflict")
	ErrCommandMissing  = errors.New("receipt_missing")
	ErrCommandID       = errors.New("invalid_request")
)

type commandCallerKey struct{}

type commandCaller struct {
	account string
	startup string
}

func WithCommandCaller(ctx context.Context, account, startup string) context.Context {
	return context.WithValue(ctx, commandCallerKey{}, commandCaller{account, startup})
}

type CommandReceipt struct {
	RequestID           string         `json:"request_id"`
	ToolID              string         `json:"tool_id"`
	Target              string         `json:"target"`
	WorkspaceID         string         `json:"workspace_id"`
	WorkspaceGeneration string         `json:"workspace_generation"`
	ProviderGeneration  string         `json:"provider_generation"`
	State               string         `json:"state"`
	Result              map[string]any `json:"result,omitempty"`
	Problem             string         `json:"problem,omitempty"`
}

type commandRecord struct {
	CommandReceipt
	Startup string `json:"startup"`
	Digest  string `json:"digest"`
}

func (s *Session) AdmitCommand(ctx context.Context, base CommandReceipt, input any) (CommandReceipt, bool, error) {
	key, caller, err := commandKey(ctx, base.RequestID)
	if err != nil {
		return CommandReceipt{}, false, err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return CommandReceipt{}, false, err
	}
	digest := sha256.Sum256(data)
	base.State, base.WorkspaceID, base.WorkspaceGeneration = "admitted", s.Workspace.ID, s.Generation
	record := commandRecord{CommandReceipt: base, Startup: caller.startup, Digest: hex.EncodeToString(digest[:])}
	body, err := json.Marshal(record)
	if err != nil {
		return CommandReceipt{}, false, err
	}
	err = s.Catalog.WritePluginDocument(ctx, commandJournalNamespace, key, 0, body)
	if err == nil {
		return base, true, nil
	}
	if !errors.Is(err, ErrPluginDocumentConflict) {
		return CommandReceipt{}, false, err
	}
	prior, _, err := s.readCommand(ctx, key)
	if err == nil && (prior.Digest != record.Digest || prior.ToolID != base.ToolID || prior.Target != base.Target ||
		prior.WorkspaceID != s.Workspace.ID) {
		err = ErrCommandConflict
	}
	return prior.outcome(caller.startup), false, err
}

func (s *Session) CompleteCommand(ctx context.Context, id, state, problem string, result any) error {
	key, caller, err := commandKey(ctx, id)
	if err != nil {
		return err
	}
	record, revision, err := s.readCommand(ctx, key)
	if err != nil {
		return err
	}
	if record.Startup != caller.startup || record.State != "admitted" || record.WorkspaceGeneration != s.Generation {
		return ErrCommandConflict
	}
	record.State, record.Problem = state, problem
	if result != nil {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &record.Result); err != nil {
			return err
		}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return s.Catalog.WritePluginDocument(ctx, commandJournalNamespace, key, revision, data)
}

func (s *Session) CommandReceipt(ctx context.Context, id string) (CommandReceipt, error) {
	key, caller, err := commandKey(ctx, id)
	if err != nil {
		return CommandReceipt{}, err
	}
	record, _, err := s.readCommand(ctx, key)
	return record.outcome(caller.startup), err
}

func (s *Session) readCommand(ctx context.Context, key string) (commandRecord, int64, error) {
	body, revision, err := s.Catalog.ReadPluginDocument(ctx, commandJournalNamespace, key)
	if err != nil {
		return commandRecord{}, 0, err
	}
	if revision == 0 {
		return commandRecord{}, 0, ErrCommandMissing
	}
	var record commandRecord
	err = json.Unmarshal(body, &record)
	return record, revision, err
}

func (r commandRecord) outcome(startup string) CommandReceipt {
	if r.Startup != startup && r.State == "admitted" {
		r.State, r.Problem = "unknown", "operation_interrupted"
	}
	return r.CommandReceipt
}

// CommandPublicationKey binds a file publication to the account and request.
func CommandPublicationKey(ctx context.Context, id string) (string, error) {
	key, _, err := commandKey(ctx, id)
	if err != nil {
		return "", err
	}
	return "command-publication:" + key, nil
}

func commandKey(ctx context.Context, id string) (string, commandCaller, error) {
	caller, ok := ctx.Value(commandCallerKey{}).(commandCaller)
	if !ok || id == "" || len(id) > 96 || strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) >= 0 {
		return "", commandCaller{}, ErrCommandID
	}
	digest := sha256.Sum256([]byte(caller.account + "\x00" + id))
	return hex.EncodeToString(digest[:]), caller, nil
}
