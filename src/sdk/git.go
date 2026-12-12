package sdk

type GitError string

func (e GitError) Error() string { return string(e) }

const (
	GitInvalidPath     GitError = "invalid_request"
	GitPathTooLong     GitError = "path_too_long"
	GitPermission      GitError = "permission_denied"
	GitMissing         GitError = "file_missing"
	GitNotRepository   GitError = "not_repository"
	GitVersionConflict GitError = "version_conflict"
	GitProviderClosed  GitError = "invalid_state"
	GitStorage         GitError = "storage_error"
	GitStaleOwner      GitError = "stale_owner"
)

const (
	GitBranchesAction          = "branches"
	GitHistoryLimit   GitError = "history_limit"
	GitBranchMissing  GitError = "branch_missing"
)

type GitBranch struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	TipOID string `json:"tip_oid"`
}

type GitBranches struct {
	Revision      string      `json:"revision"`
	Cursor        string      `json:"cursor"`
	HeadState     string      `json:"head_state"`
	CheckedOutRef string      `json:"checked_out_ref,omitempty"`
	HeadOID       string      `json:"head_oid,omitempty"`
	Branches      []GitBranch `json:"branches"`
}

const ProviderGenerationMeta = "gasset.framework/provider_generation"

func GitWorkerActions() []string {
	return []string{"status", "history", "diff", "stage", "unstage", "prepare_commit", "commit"}
}
