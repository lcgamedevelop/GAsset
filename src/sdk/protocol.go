package sdk

const ProtocolVersion = 2
const FrameLimit = 256 << 10

const (
	FilesProviderID       = "gasset.explorer"
	FilesViewID           = "gasset.explorer.files"
	BindingFiles          = "workspace.files"
	BindingClassDiagrams  = "workspace.class-diagrams"
	BindingMindMaps       = "workspace.mind-maps"
	BindingArtboards      = "workspace.artboards"
	BindingVersionControl = "workspace.version-control"
	BindingUnity          = "workspace.unity"
	EventCatalogChanged   = "workspace.catalog.changed"
)

type ResourceType struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Extensions []string `json:"extensions"`
	Header     string   `json:"header,omitempty"`
	Renderer   string   `json:"renderer,omitempty"`
	Icon       string   `json:"icon,omitempty"`
}

type Capability struct {
	PlanAction string   `json:"planAction,omitempty"`
	ID         string   `json:"id"`
	Action     string   `json:"action"`
	Types      []string `json:"types,omitempty"`
}

type UIContribution struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Kind        string   `json:"kind"`
	TypeIDs     []string `json:"types,omitempty"`
	QueryAction string   `json:"queryAction,omitempty"`
	Navigation  bool     `json:"navigation,omitempty"`
}

type SettingsPage struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Note  string `json:"note,omitempty"`
}

// Command exposes a private worker action under a package-qualified MCP tool name.
// The action receives bounded data and a workspace identity supplied by the host.
type Command struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Writes bool   `json:"writes,omitempty"`
}

type WorkspaceCommandRequest struct {
	WorkspaceID string         `json:"workspace_id"`
	Data        map[string]any `json:"data"`
}

type WorkspaceCommandResult struct {
	Data map[string]any `json:"data"`
}

type Subscription struct {
	Event  string `json:"event"`
	Action string `json:"action"`
}

type CatalogChange struct {
	RootID string `json:"root_id"`
	Path   string `json:"path"`
}

type CatalogEvent struct {
	WorkspaceID string          `json:"workspace_id"`
	Generation  string          `json:"generation"`
	Revision    int64           `json:"revision"`
	Changes     []CatalogChange `json:"changes,omitempty"`
	Refresh     bool            `json:"refresh,omitempty"`
}

type Manifest struct {
	ID                     string            `json:"id"`
	Name                   string            `json:"name"`
	Version                string            `json:"version"`
	Protocol               int               `json:"protocol"`
	Executables            map[string]string `json:"executables"`
	Types                  []ResourceType    `json:"types,omitempty"`
	Actions                []string          `json:"actions"`
	Capabilities           []Capability      `json:"capabilities,omitempty"`
	Views                  []UIContribution  `json:"views,omitempty"`
	Bindings               []string          `json:"bindings,omitempty"`
	Settings               []SettingsPage    `json:"settings,omitempty"`
	Commands               []Command         `json:"commands,omitempty"`
	Subscriptions          []Subscription    `json:"subscriptions,omitempty"`
	Locales                map[string]string `json:"locales,omitempty"`
	RuntimeFiles           []string          `json:"runtimeFiles,omitempty"`
	Icon                   string            `json:"icon,omitempty"`
	Index                  int               `json:"index,omitempty"`
	Scope                  string            `json:"scope,omitempty"`
	Stage                  string            `json:"stage,omitempty"`
	SharedWorkspaceRuntime bool              `json:"sharedWorkspaceRuntime,omitempty"`
	HeadlessSupport        *bool             `json:"headlessSupport,omitempty"`
	SettingsSchemaID       string            `json:"settingsSchemaId,omitempty"`
	SettingsSchemaVersion  int               `json:"settingsSchemaVersion,omitempty"`
}

type OwnerRef struct {
	ProviderID string `json:"providerId"`
	Generation string `json:"generation"`
	Scope      string `json:"scope"`
}

type PreviewSource struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

type FileRequest struct {
	Path string `json:"path" jsonschema:"absolute path to the selected asset"`
	Root string `json:"root" jsonschema:"absolute mounted root for the asset"`
}

type Inspection struct {
	Title   string         `json:"title,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	Width   int            `json:"width,omitempty"`
	Height  int            `json:"height,omitempty"`
	Project string         `json:"project,omitempty"`
	Preview *PreviewSource `json:"preview,omitempty"`
}

type RepositoryRequest struct {
	Ref      string      `json:"ref,omitempty" jsonschema:"HEAD, all, or an exact local or remote-tracking ref"`
	Root     string      `json:"root" jsonschema:"absolute path of the mounted repository"`
	File     string      `json:"file,omitempty" jsonschema:"repository-relative file path"`
	Revision string      `json:"revision,omitempty" jsonschema:"commit to compare with its parent"`
	Staged   bool        `json:"staged,omitempty" jsonschema:"compare the staged version against HEAD"`
	Identity string      `json:"identity,omitempty" jsonschema:"validated identity of the registered worktree"`
	Message  string      `json:"message,omitempty" jsonschema:"confirmed local commit message"`
	Cursor   string      `json:"cursor,omitempty" jsonschema:"continuation returned by repository history"`
	Limit    *int        `json:"limit,omitempty" jsonschema:"history page size from 1 to 100, defaults to 40"`
	SVN      *SvnRequest `json:"svn,omitempty"`
}

type Change struct {
	Path         string     `json:"path"`
	Status       string     `json:"status"`
	Removed      bool       `json:"removed,omitempty"`
	Staged       bool       `json:"staged,omitempty"`
	PreviousPath string     `json:"previous_path,omitempty"`
	SVN          *SvnChange `json:"svn,omitempty"`
}

type RepositoryStatus struct {
	Branch        string       `json:"branch"`
	Head          string       `json:"head,omitempty"`
	Changes       []Change     `json:"changes"`
	Truncated     bool         `json:"truncated,omitempty"`
	StatusProblem string       `json:"status_problem,omitempty"`
	SVN           *SvnLocation `json:"svn,omitempty"`
}

type CommitReview struct {
	Branch       string        `json:"branch"`
	Revision     string        `json:"revision"`
	CanCommit    bool          `json:"can_commit"`
	HasConflicts bool          `json:"has_conflicts"`
	Files        []Change      `json:"changes"`
	Destination  string        `json:"destination,omitempty"`
	SVNProblem   *SvnPathIssue `json:"svn_problem,omitempty"`
}

type CommitReceipt struct {
	RequestID     string        `json:"request_id,omitempty"`
	Effects       string        `json:"effects"`
	CommitOID     string        `json:"commit_oid"`
	PreviousHead  string        `json:"previous_head"`
	Diagnostic    string        `json:"diagnostic,omitempty"`
	Revision      string        `json:"revision,omitempty"`
	Conflicts     []string      `json:"conflicts,omitempty"`
	StatusProblem string        `json:"status_problem,omitempty"`
	Operation     string        `json:"operation,omitempty"`
	SVNProblem    *SvnPathIssue `json:"svn_problem,omitempty"`
}

type Commit struct {
	ParentOIDs []string `json:"parent_oids,omitempty"`
	Shallow    bool     `json:"shallow,omitempty"`
	Hash       string   `json:"hash"`
	OID        string   `json:"oid"`
	ShortOID   string   `json:"short_oid"`
	Subject    string   `json:"subject"`
	Author     string   `json:"author"`
	Date       string   `json:"date"`
	Time       string   `json:"time"`
}

type History struct {
	Revision       string   `json:"revision,omitempty"`
	BranchRevision string   `json:"branch_revision,omitempty"`
	Head           string   `json:"head"`
	Cursor         string   `json:"cursor"`
	Commits        []Commit `json:"commits"`
}

type Difference struct {
	Before     string `json:"before"`
	After      string `json:"after"`
	Binary     bool   `json:"binary,omitempty"`
	Properties string `json:"properties,omitempty"`
}
