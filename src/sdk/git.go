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

const ProviderGenerationMeta = "gasset.framework/provider_generation"

func GitWorkerActions() []string {
	return []string{"status", "history", "diff", "stage", "unstage", "prepare_commit", "commit"}
}
