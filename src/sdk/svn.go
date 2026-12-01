package sdk

import "slices"

const SvnClientUnavailable GitError = "svn_client_unavailable"

// SvnWorkerActions lists the operations that activate the SVN backend.
func SvnWorkerActions() []string {
	return []string{
		"svn_inspect", "svn_status", "svn_scopes", "svn_history", "svn_diff",
		"svn_prepare_commit", "svn_commit", "svn_add", "svn_update", "svn_switch",
		"svn_capture_comparison", "svn_read_comparison_asset",
	}
}

func SupportsSVN(actions []string) bool {
	for _, action := range SvnWorkerActions() {
		if !slices.Contains(actions, action) {
			return false
		}
	}
	return true
}

type SvnTarget struct {
	Path    string `json:"path" jsonschema:"path relative to the working-copy root"`
	Subtree bool   `json:"subtree,omitempty" jsonschema:"explicitly include the scheduled directory subtree effect"`
}

type SvnLocation struct {
	Location        string `json:"location"`
	WorkingRevision string `json:"working_revision,omitempty"`
	RevisionState   string `json:"revision_state"`
	StatusRevision  string `json:"status_revision"`
	CanSwitch       bool   `json:"can_switch"`
}

type SvnChange struct {
	Selectable   bool   `json:"selectable"`
	Addable      bool   `json:"addable,omitempty"`
	Subtree      bool   `json:"subtree,omitempty"`
	Properties   bool   `json:"properties,omitempty"`
	Problem      string `json:"problem,omitempty"`
	CopySource   string `json:"copy_source,omitempty"`
	CopyRevision string `json:"copy_revision,omitempty"`
	PendingEdits int    `json:"pending_edits,omitempty"`
}

type SvnScope struct {
	ID       string `json:"id"`
	Location string `json:"location"`
	Kind     string `json:"kind"`
}

type SvnScopes struct {
	Scopes []SvnScope `json:"scopes"`
}

// SvnRequest is a host-to-worker request. The host supplies its mounted roots
// and the identity of the registered working copy.
type SvnRequest struct {
	Roots   []string    `json:"roots,omitempty"`
	Scope   string      `json:"scope,omitempty"`
	Targets []SvnTarget `json:"targets,omitempty"`
}

type SvnInspection struct {
	Identity string `json:"identity"`
}

type SvnPathIssue struct {
	Code string `json:"code"`
	Path string `json:"path"`
}
