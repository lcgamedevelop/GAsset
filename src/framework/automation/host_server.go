package automation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

const workspaceMCPPath = "/mcp/workspaces/"

type hostRoutes struct {
	mu          sync.Mutex
	identity    remoteIdentity
	options     Options
	files       *library.Files
	providers   *plugins.Host
	writes      bool
	application http.Handler
	workspaces  map[string]*workspaceRoute
	syncPlans   *syncPlanService
	tasks       *tasks.Registry
	closed      bool
}

type remoteBinding struct {
	identity  remoteIdentity
	workspace bool
}

type remoteBindingKey struct{}

// StartHost starts an authenticated listener before any workspace has to be opened.
func StartHost(ctx context.Context, files *library.Files, providers *plugins.Host, writes bool, options Options) (*Server, error) {
	if options.Remote == nil || options.Remote.OpenWorkspace == nil || options.Settings == nil {
		return nil, errors.New("host MCP requires a workspace runtime")
	}
	if err := options.resolveRemoteState(); err != nil {
		return nil, err
	}
	if options.Remote.SFTP != nil {
		var paths []string
		for _, workspace := range options.Settings.Snapshot().Workspaces {
			for _, root := range workspace.Roots {
				paths = append(paths, root.Path)
			}
		}
		if err := options.Remote.SFTP.validateMounts(paths); err != nil {
			return nil, err
		}
	}
	store, err := openSyncPlanStore(ctx, options.Remote.StateDirectory)
	if err != nil {
		return nil, err
	}
	plans := newSyncPlanService(ctx, store)
	server, err := startMCP(ctx, "", options, func(server *Server) http.Handler {
		identity := remoteHostIdentity(options.Remote, nil, server.Grant.Token)
		routes := &hostRoutes{identity: identity, options: options, files: files, providers: providers,
			writes: writes, workspaces: make(map[string]*workspaceRoute), syncPlans: plans, tasks: tasks.FromContext(ctx)}
		commands := newMCPCommands()
		registerRemoteWorkspaceList(commands, identity, routes.list)
		routes.registerWorkspaceTransfers(commands)
		routes.registerSyncPlans(commands)
		routes.registerTasks(commands)
		remoteTool(commands, identity, false, "gasset.framework.workspace.open", "Open a granted workspace and return its MCP scope.",
			func(ctx context.Context, req workspaceRequest) (remoteWorkspace, error) {
				route, err := routes.resolve(ctx, req.ID, true)
				if err != nil {
					return remoteWorkspace{}, err
				}
				return routes.describe(route.session.Workspace, route), nil
			})
		if options.Administration && options.Remote.WorkspaceLimit == "" {
			remoteTool(commands, identity, false, "gasset.framework.workspace.add", "Register a workspace with folders mounted on this host.",
				func(_ context.Context, req struct {
					Name   string   `json:"name"`
					Mounts []string `json:"mounts"`
				}) (remoteWorkspace, error) {
					if err := options.Remote.SFTP.validateMounts(req.Mounts); err != nil {
						return remoteWorkspace{}, err
					}
					workspace, err := options.Settings.Add(req.Name, req.Mounts)
					if err == nil && options.WorkspaceChanged != nil {
						options.WorkspaceChanged()
					}
					return routes.describe(workspace, nil), err
				})
		}
		if options.Administration && options.Remote.CloseWorkspace != nil {
			remoteTool(commands, identity, false, "gasset.framework.workspace.close", "Drain an open workspace and retire its generation.",
				func(_ context.Context, req workspaceRequest) (map[string]bool, error) {
					err := routes.closeWorkspace(req.ID)
					return map[string]bool{"closed": err == nil}, err
				})
		}
		registerRemoteHostStatus(commands, identity, options)
		registerDesktopSettings(commands, options)
		registerCachePolicy(commands, options)
		registerDesktopUpdates(commands, options)
		registerProviderCatalog(commands, providers)
		changed := options.ProvidersChanged
		options.ProvidersChanged = func() {
			routes.refresh()
			if changed != nil {
				changed()
			}
		}
		registerProviders(commands, providers, options)
		registerStopHost(commands, options)
		routes.application = mcpHandler(commands)
		server.StartupID, server.workspaceURLs = identity.startup, true
		server.refreshWorkspaceTools, server.closeRoutes = routes.refresh, routes.close
		return routes
	})
	if err != nil {
		plans.close()
	}
	return server, err
}

type workspaceRequest struct {
	ID string `json:"workspace_id"`
}

func (s *Server) WorkspaceEndpoint(id string) string {
	return strings.TrimSuffix(s.Grant.Endpoint, "/mcp") + workspaceMCPPath + id
}

func (h *hostRoutes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req, err := readRemoteRequest(r)
	if err != nil {
		http.Error(w, "MCP request exceeds its byte limit", http.StatusRequestEntityTooLarge)
		return
	}
	if respondDiscovery(w, r, h.identity, req) {
		return
	}
	scope, scoped := req.Params.Meta["gasset.framework/scope"]
	scopeValues, _ := scope.(map[string]any)
	pathID := strings.TrimPrefix(r.URL.Path, workspaceMCPPath)
	workspacePath := strings.HasPrefix(r.URL.Path, workspaceMCPPath)
	var workspaceID string
	if workspacePath {
		workspaceID = pathID
		if workspaceID == "" || strings.Contains(workspaceID, "/") {
			http.NotFound(w, r)
			return
		}
	} else if scopeValues["kind"] == "workspace" {
		workspaceID, _ = scopeValues["workspace_id"].(string)
		if workspaceID == "" {
			writeMCPProblem(w, req, "permission_denied")
			return
		}
	}
	if workspaceID == "" {
		h.serveBound(w, r, req, h.application, h.identity, false, scoped)
		return
	}
	if scoped {
		// Validate the host and account before opening or revealing a workspace.
		identity := h.identity
		identity.workspace = workspaceID
		identity.generation, _ = scopeValues["generation"].(string)
		if code := identity.authorizeMeta(req.Params.Meta, true); code != "" {
			writeMCPProblem(w, req, code)
			return
		}
	}
	route, err := h.resolve(r.Context(), workspaceID, workspacePath && !scoped)
	if err != nil {
		writeMCPProblem(w, req, err.Error())
		return
	}
	h.serveBound(w, r, req, route, h.identity.forWorkspace(route.session), true, scoped)
}

func (h *hostRoutes) serveBound(w http.ResponseWriter, r *http.Request, req remoteRequest, handler http.Handler,
	identity remoteIdentity, workspace, scoped bool) {
	if scoped {
		if code := identity.authorizeMeta(req.Params.Meta, workspace); code != "" {
			writeMCPProblem(w, req, code)
			return
		}
	}
	ctx := context.WithValue(r.Context(), remoteBindingKey{}, remoteBinding{identity, workspace})
	handler.ServeHTTP(w, r.WithContext(tasks.WithOwner(ctx, identity.taskOwner())))
}

func writeMCPProblem(w http.ResponseWriter, req remoteRequest, code string) {
	if len(req.ID) == 0 {
		http.Error(w, "MCP scope unavailable", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID,
		"error": map[string]any{"code": -32000, "message": code}})
}

func (h *hostRoutes) allowed(id string) bool {
	limit := h.options.Remote.WorkspaceLimit
	return id != "" && (limit == "" || id == limit)
}

func (h *hostRoutes) resolve(ctx context.Context, id string, open bool) (*workspaceRoute, error) {
	if !h.allowed(id) {
		return nil, errors.New("permission_denied")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.New("stale_session")
	}
	if route := h.workspaces[id]; route != nil {
		if route.session.Context.Err() == nil {
			return route, nil
		}
		route.close()
		delete(h.workspaces, id)
	}
	if _, ok := h.options.Settings.Lookup(id); !ok {
		return nil, errors.New("permission_denied")
	}
	if !open {
		return nil, errors.New("stale_session")
	}
	session, err := h.options.Remote.OpenWorkspace(ctx, id)
	if err != nil {
		return nil, errors.New("operation_failed")
	}
	identity := h.identity.forWorkspace(session)
	workspaceOptions := h.options
	workspaceOptions.Administration = false
	route := newWorkspaceRoute(session, h.files, h.providers, h.writes, workspaceOptions, &identity, false)
	h.workspaces[id] = route
	context.AfterFunc(session.Context, route.close)
	return route, nil
}

func (h *hostRoutes) list(context.Context) ([]remoteWorkspace, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := make([]remoteWorkspace, 0)
	for _, workspace := range h.options.Settings.Snapshot().Workspaces {
		if h.allowed(workspace.ID) {
			result = append(result, h.describe(workspace, h.workspaces[workspace.ID]))
		}
	}
	return result, nil
}

func (h *hostRoutes) describe(workspace library.Workspace, route *workspaceRoute) remoteWorkspace {
	value := remoteWorkspace{ID: workspace.ID, Name: workspace.Name, MCPPath: workspaceMCPPath + workspace.ID}
	if route != nil && route.session.Context.Err() == nil {
		value.Open, value.Generation = true, h.identity.forWorkspace(route.session).generation
	}
	return value
}

func (h *hostRoutes) closeWorkspace(id string) error {
	if !h.allowed(id) {
		return errors.New("permission_denied")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.options.Remote.CloseWorkspace(id)
	if route := h.workspaces[id]; route != nil {
		route.close()
		delete(h.workspaces, id)
	}
	return err
}

func (h *hostRoutes) refresh() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, route := range h.workspaces {
		if route.session.Context.Err() == nil {
			route.refresh()
			route.session.Refresh()
		}
	}
}

func (h *hostRoutes) close() {
	h.mu.Lock()
	h.closed = true
	routes := h.workspaces
	h.workspaces = nil
	h.mu.Unlock()
	h.syncPlans.close()
	for _, route := range routes {
		route.close()
	}
}
