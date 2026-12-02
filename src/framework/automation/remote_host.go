package automation

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const remoteProtocol = "2026-07-28"

type RemoteHost struct {
	ServerID         string
	AccountID        string
	StateDirectory   string
	Status           func() HostStatus
	OpenWorkspace    func(context.Context, string) (*library.Session, error)
	CloseWorkspace   func(string) error
	WorkspaceLimit   string
	SFTP             *SFTPHost
	transferSettings *transferSettings
}

func (options *Options) resolveRemoteState() error {
	if options.Remote == nil {
		return nil
	}
	remote := *options.Remote
	directory, err := filepath.EvalSymlinks(remote.StateDirectory)
	if err != nil {
		return err
	}
	remote.StateDirectory, err = filepath.Abs(directory)
	if err != nil {
		return err
	}
	defaults := library.DefaultTransferPolicy()
	if remote.SFTP != nil && remote.SFTP.settings.TransferPolicy.FileMaxBytes != 0 {
		defaults = remote.SFTP.settings.TransferPolicy
	}
	remote.transferSettings, err = openTransferSettings(remote.StateDirectory, defaults)
	if err != nil {
		return err
	}
	options.Remote = &remote
	return nil
}

type HostStatus struct {
	StateDirectory    string                  `json:"state_directory"`
	Socket            string                  `json:"socket"`
	StartupScan       bool                    `json:"startup_scan"`
	OpenedWorkspaces  int                     `json:"opened_workspaces"`
	BackgroundPlugins []string                `json:"background_plugins"`
	TransferPolicy    *library.TransferPolicy `json:"transfer_policy,omitempty"`
	TransferDefaults  *library.TransferPolicy `json:"transfer_policy_defaults,omitempty"`
	PolicyRevision    string                  `json:"transfer_policy_revision,omitempty"`
}

type remoteIdentity struct {
	server     string
	account    string
	grant      string
	startup    string
	generation string
	workspace  string
}

func remoteHostIdentity(host *RemoteHost, session *library.Session, token string) remoteIdentity {
	identity := remoteIdentity{server: host.ServerID, account: host.account(token), startup: rand.Text()}
	if host.AccountID != "" {
		identity.grant = mcpGrantRevision(token)
	}
	if session != nil {
		identity = identity.forWorkspace(session)
	}
	return identity
}

func mcpGrantRevision(token string) string {
	digest := sha256.Sum256([]byte("gasset.remote.grant\x00" + token))
	return hex.EncodeToString(digest[:16])
}

func (i remoteIdentity) grantRevision() string {
	if i.grant == "" {
		return "1"
	}
	return i.grant
}

func (remote *RemoteHost) account(token string) string {
	if remote != nil && remote.AccountID != "" {
		return remote.AccountID
	}
	return host.MCPAccountIDForToken(token)
}

func (i remoteIdentity) forWorkspace(session *library.Session) remoteIdentity {
	i.workspace = session.Workspace.ID
	i.generation = remoteWorkspaceGeneration(session.Scope())
	return i
}

func remoteWorkspaceGeneration(scope string) string {
	generation := sha256.Sum256([]byte(scope))
	return strconv.FormatUint(binary.BigEndian.Uint64(generation[:8])|1, 10)
}

type remoteRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		Name string         `json:"name"`
		Meta map[string]any `json:"_meta"`
	} `json:"params"`
}

func readRemoteRequest(r *http.Request) (remoteRequest, error) {
	var req remoteRequest
	if r.Method != http.MethodPost {
		return req, nil
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return req, err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if json.Unmarshal(body, &req) != nil {
		return remoteRequest{}, nil
	}
	return req, nil
}

func remoteDiscover(w http.ResponseWriter, r *http.Request, identity remoteIdentity) bool {
	request, err := readRemoteRequest(r)
	if err != nil {
		http.Error(w, "MCP request exceeds its byte limit", http.StatusRequestEntityTooLarge)
		return true
	}
	return respondDiscovery(w, r, identity, request)
}

func respondDiscovery(w http.ResponseWriter, r *http.Request, identity remoteIdentity, request remoteRequest) bool {
	requested, _ := request.Params.Meta["io.modelcontextprotocol/protocolVersion"].(string)
	if request.Method != "server/discover" {
		// The shipped client carries the version in the request metadata.
		if requested == remoteProtocol && (request.Method == "tools/list" || request.Method == "tools/call") {
			if r.Header.Get("Mcp-Protocol-Version") == "" {
				r.Header.Set("Mcp-Protocol-Version", remoteProtocol)
			}
			if r.Header.Get("Mcp-Method") == "" {
				r.Header.Set("Mcp-Method", request.Method)
			}
			if request.Method == "tools/call" && r.Header.Get("Mcp-Name") == "" {
				r.Header.Set("Mcp-Name", request.Params.Name)
			}
		}
		return false
	}
	if request.JSONRPC != "2.0" || len(request.ID) == 0 {
		http.Error(w, "Invalid discovery request", http.StatusBadRequest)
		return true
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	if requested != remoteProtocol {
		reply["error"] = map[string]any{"code": -32022, "message": "incompatible protocol version"}
	} else {
		reply["result"] = map[string]any{
			"resultType": "complete", "supportedVersions": []string{remoteProtocol},
			"server_id": identity.server, "account_id": identity.account, "grant_revision": identity.grantRevision(),
			"capabilities": map[string]any{"tools": struct{}{}},
			"_meta":        map[string]any{"gasset.framework/startup_id": identity.startup},
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(reply)
	return true
}

func (i remoteIdentity) authorize(ctx context.Context, request *mcp.CallToolRequest, workspace bool) string {
	if binding, ok := ctx.Value(remoteBindingKey{}).(remoteBinding); ok &&
		binding.identity == i && binding.workspace == workspace {
		return ""
	}
	return i.authorizeMeta(request.Params.GetMeta(), workspace)
}

func (i remoteIdentity) authorizeMeta(meta map[string]any, workspace bool) string {
	if meta["gasset.framework/server_id"] != i.server || meta["gasset.framework/account_id"] != i.account {
		return "permission_denied"
	}
	if meta["gasset.framework/startup_id"] != i.startup || meta["gasset.framework/grant_revision"] != i.grantRevision() {
		return "stale_session"
	}
	scope, _ := meta["gasset.framework/scope"].(map[string]any)
	if workspace {
		if scope["kind"] != "workspace" || scope["workspace_id"] != i.workspace {
			return "permission_denied"
		}
		if scope["generation"] != i.generation {
			return "stale_session"
		}
	} else if scope["kind"] != "application" {
		return "permission_denied"
	}
	return ""
}

func remoteProblem(code string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: code}},
		StructuredContent: map[string]string{"code": code}}
}

func transferTool[In, Out any](server *mcp.Server, i remoteIdentity, suffix, description string, fn func(context.Context, In) (Out, error)) {
	remoteTool(server, i, true, transferPrefix+suffix, description, fn)
}

func remoteTool[In, Out any](server *mcp.Server, i remoteIdentity, workspace bool, name, description string,
	fn func(context.Context, In) (Out, error)) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, any, error) {
			if code := i.authorize(ctx, req, workspace); code != "" {
				return remoteProblem(code), nil, nil
			}
			result, err := fn(ctx, args)
			if err != nil {
				code := "operation_failed"
				switch {
				case errors.Is(err, library.ErrConflict):
					code = "already_exists"
				case errors.Is(err, library.ErrSourceRevision):
					code = "stale_handle"
				case err.Error() == "permission_denied", errors.Is(err, errInvalidLease):
					code = err.Error()
				case errors.Is(err, library.ErrCommandConflict), errors.Is(err, library.ErrCommandID), errors.Is(err, errSyncPlanMissing),
					err.Error() == "invalid_state", err.Error() == "invalid_request", err.Error() == "resource_exhausted":
					code = err.Error()
				}
				problem := remoteProblem(code)
				if receipt, ok := any(result).(uploadReceipt); ok && (receipt.Path != "" || receipt.Batch != nil) {
					problem.StructuredContent = map[string]any{"code": code, "receipt": receipt}
				}
				if receipt, ok := any(result).(sftpMoveReceipt); ok && (receipt.OperationID != "" || receipt.UndoToken != "") {
					problem.StructuredContent = map[string]any{"code": code, "receipt": receipt}
				}
				return problem, nil, nil
			}
			return nil, result, nil
		})
}

type remoteWorkspace struct {
	ID         string `json:"workspace_id"`
	Name       string `json:"name"`
	Generation string `json:"generation"`
	Open       bool   `json:"open"`
	MCPPath    string `json:"mcp_path,omitempty"`
}

type remoteMount struct {
	ID           string   `json:"root_id"`
	Name         string   `json:"name"`
	State        string   `json:"state"`
	AllowedPaths []string `json:"allowed_paths"`
}

type remoteBrowseRequest struct {
	Root         string            `json:"root_id"`
	Path         string            `json:"path"`
	Search       string            `json:"search,omitempty"`
	Hidden       bool              `json:"hidden,omitempty"`
	Offset       int               `json:"offset,omitempty"`
	Limit        int               `json:"limit,omitempty"`
	FoldersFirst bool              `json:"folders_first,omitempty"`
	Sort         *library.SortSpec `json:"sort,omitempty"`
	Extensions   []string          `json:"extensions,omitempty" jsonschema:"up to 64 exact suffixes with leading dots, or an empty string for no extension"`
}

type remoteEntry struct {
	Type     library.FileType `json:"type,omitzero"`
	Kind     string           `json:"kind"`
	Name     string           `json:"name"`
	Path     string           `json:"path"`
	Bytes    int64            `json:"bytes"`
	AssetID  int64            `json:"asset_id,omitempty"`
	Revision string           `json:"revision,omitempty"`
}

type remotePage struct {
	Entries    []remoteEntry `json:"entries"`
	HasMore    bool          `json:"has_more"`
	Complete   bool          `json:"complete"`
	Sortable   bool          `json:"sortable"`
	NewFolder  bool          `json:"new_folder,omitempty"`
	Filterable bool          `json:"filterable,omitempty"`
	Revision   int64         `json:"catalog_revision,omitempty"`
}

func registerRemoteWorkspaceList(server *mcp.Server, id remoteIdentity, list func(context.Context) ([]remoteWorkspace, error)) {
	type workspaces struct {
		Workspaces []remoteWorkspace `json:"workspaces"`
	}
	remoteTool(server, id, false, "gasset.framework.workspace.list", "List workspaces granted to this account.",
		func(ctx context.Context, _ struct{}) (workspaces, error) {
			result, err := list(ctx)
			return workspaces{result}, err
		})
}

func registerRemoteHostStatus(server *mcp.Server, id remoteIdentity, options Options) {
	if options.Administration && options.Remote.Status != nil {
		remoteTool(server, id, false, "gasset.framework.server.status", "Read headless host launch settings.",
			func(_ context.Context, _ struct{}) (HostStatus, error) {
				status := options.Remote.Status()
				policy := options.Remote.transferSettings.policy()
				status.TransferPolicy, status.PolicyRevision = &policy, policy.Revision()
				if store := options.Remote.transferSettings; store != nil {
					defaults := store.defaults
					status.TransferDefaults = &defaults
				}
				return status, nil
			})
	}
	if options.Administration && options.Remote.transferSettings != nil {
		remoteTool(server, id, false, "gasset.framework.server.set_transfer_policy", "Save the host transfer and comparison settings for new work.",
			func(ctx context.Context, request struct {
				Revision string                 `json:"revision"`
				Policy   library.TransferPolicy `json:"policy"`
			}) (library.TransferPolicy, error) {
				err := options.Remote.transferSettings.apply(ctx, request.Revision, request.Policy)
				return options.Remote.transferSettings.policy(), err
			})
	}
}

func registerRemoteWorkspace(server *mcp.Server, id remoteIdentity, b *transferBroker, providers *plugins.Host, writes bool) {
	session := b.session
	type mounts struct {
		Directories []remoteMount `json:"directories"`
	}
	remoteTool(server, id, true, "gasset.framework.workspace.status", "List all mounts in the granted workspace.",
		func(_ context.Context, _ struct{}) (mounts, error) {
			result := mounts{make([]remoteMount, 0, len(session.Workspace.Roots))}
			for _, root := range session.Workspace.Roots {
				if b.permits(root.ID, "") {
					result.Directories = append(result.Directories, remoteMount{root.ID, root.Label(), "online", []string{""}})
				}
			}
			return result, nil
		})
	remoteTool(server, id, true, "gasset.framework.resource.browse", "Browse a scoped mounted directory.",
		func(ctx context.Context, req remoteBrowseRequest) (remotePage, error) {
			if req.Hidden || !b.permits(req.Root, req.Path) {
				return remotePage{}, errors.New("permission_denied")
			}
			if req.Limit < 1 || req.Limit > 100 || req.Offset < 0 || len(req.Search) > 4096 {
				return remotePage{}, errors.New("invalid browse request")
			}
			sort := library.DefaultSort()
			sort.FoldersFirst = req.FoldersFirst
			if req.Sort != nil {
				sort = *req.Sort
				if err := sort.Validate(); err != nil {
					return remotePage{}, err
				}
			}
			query := library.Query{RootID: req.Root, Directory: req.Path, Search: req.Search,
				HideDotfiles: true, Offset: req.Offset, Limit: req.Limit + 1, Sort: sort, KeepFolders: true}
			if err := query.SetExtensionFilters(req.Extensions); err != nil {
				return remotePage{}, err
			}
			before, err := session.Catalog.Revision(ctx)
			if err != nil {
				return remotePage{}, err
			}
			rows, err := session.Catalog.List(ctx, query)
			if err != nil {
				return remotePage{}, err
			}
			revision, err := session.Catalog.Revision(ctx)
			if err != nil {
				return remotePage{}, err
			}
			result := remotePage{Entries: make([]remoteEntry, 0, req.Limit), HasMore: len(rows) > req.Limit,
				Complete: before == revision && !session.Status().Running, Sortable: true, NewFolder: writes && b.files != nil,
				Filterable: providers != nil, Revision: revision}
			for _, row := range rows[:min(len(rows), req.Limit)] {
				if !b.permits(row.RootID, row.Relative) {
					continue
				}
				kind := "file"
				if row.Directory {
					kind = "directory"
				}
				entry := remoteEntry{Kind: kind, Name: row.Name, Path: row.Relative, Bytes: row.Size, Type: row.Type}
				if permitsRemoteMutation(session.Workspace, b.stateDirectory, row) {
					entry.AssetID, entry.Revision = row.ID, revisionOf(row)
				}
				result.Entries = append(result.Entries, entry)
			}
			return result, nil
		})
	if providers != nil && session.Catalog != nil {
		type extensionRequest struct {
			Root   string `json:"root_id" jsonschema:"mounted root ID"`
			Path   string `json:"path" jsonschema:"directory relative to the mount"`
			Search string `json:"search,omitempty" jsonschema:"case-sensitive extension substring"`
		}
		remoteTool(server, id, true, "gasset.framework.resource.file_extensions", "List registered and indexed extensions for a granted directory.",
			func(ctx context.Context, req extensionRequest) (plugins.FileExtensionOptions, error) {
				if !b.permits(req.Root, req.Path) {
					return plugins.FileExtensionOptions{}, errors.New("permission_denied")
				}
				query := library.Query{RootID: req.Root, Directory: req.Path, HideDotfiles: true}
				return providers.FileExtensionOptions(ctx, session, query, req.Search, func(relative string) bool {
					return b.permits(req.Root, relative)
				})
			})
	}
}
