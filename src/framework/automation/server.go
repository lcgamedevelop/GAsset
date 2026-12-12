package automation

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Grant struct {
	Endpoint  string `json:"url"`
	Token     string `json:"token"`
	Workspace string `json:"workspace"`
}

type Server struct {
	Grant                 Grant
	StartupID             string
	http                  *http.Server
	done                  chan struct{}
	refreshWorkspaceTools func()
	workspaceURLs         bool
	closeRoutes           func()
	closeOnce             sync.Once
	closeErr              error
}

type stopRequestKey struct{}
type afterResponseKey struct{}

type Options struct {
	Remote                 *RemoteHost
	Icons                  *preferences.IconStore
	IconsChanged           func()
	DesktopSettings        *preferences.DesktopStore
	DesktopUpdater         DesktopUpdater
	SettingsChanged        func()
	WorkspacePolicyChanged func(*library.Session)
	Listen                 string
	Token                  string
	Certificate            string
	Key                    string
	AllowHTTP              bool
	OnStop                 func()
	Settings               *library.Workspaces
	SortChanged            func(library.SortSpec)
	FileClipboard          func(context.Context, string, FileClipboardAction, library.Entry) error
	WorkspaceChanged       func()
	IgnoreSettings         *library.GlobalIgnoreStore
	SetGlobalIgnores       func(context.Context, library.GlobalIgnores) error
	ChangeMount            func(context.Context, library.MountChange) (library.MountReceipt, func(), error)
	Thumbnails             *thumbnails.Service
	ThumbnailsChanged      func()
	Administration         bool
	ProvidersChanged       func()
	WorkspaceTools         func(*mcp.Server, *library.Session, *library.Files, *plugins.Host, bool) func()
}

type ListRequest struct {
	Root       string            `json:"root,omitempty" jsonschema:"mounted root ID for a folder query"`
	Directory  string            `json:"directory,omitempty" jsonschema:"path relative to the root"`
	Search     string            `json:"search,omitempty"`
	Limit      int               `json:"limit,omitempty"`
	Sort       *library.SortSpec `json:"sort,omitempty"`
	Types      []string          `json:"types,omitempty"`
	Extensions []string          `json:"extensions,omitempty" jsonschema:"up to 64 exact suffixes with leading dots, or an empty string for no extension"`
	Cursor     string            `json:"cursor,omitempty"`
}

type ListResult struct {
	Entries    []ListedAsset `json:"entries"`
	More       bool          `json:"more"`
	Cursor     string        `json:"cursor,omitempty"`
	Revision   int64         `json:"catalogRevision"`
	Complete   bool          `json:"complete"`
	Diagnostic string        `json:"diagnostic,omitempty"`
}

type ListedAsset struct {
	library.Entry
	Revision string `json:"revision"`
}

type ProviderResult struct {
	Providers []string `json:"providers"`
}

type ActionRequest struct {
	Action            library.Action `json:"action"`
	SourceID          int64          `json:"sourceId,omitempty" jsonschema:"asset ID from list_assets"`
	SourceRevision    string         `json:"sourceRevision,omitempty" jsonschema:"revision of the asset selected from list_assets"`
	DestinationRoot   string         `json:"destinationRoot,omitempty"`
	DestinationFolder string         `json:"destinationFolder,omitempty"`
	DirectoryIdentity string         `json:"directory_identity,omitempty" jsonschema:"expected physical destination identity for folder creation"`
	Name              string         `json:"name,omitempty"`
	KeepBoth          bool           `json:"keepBoth,omitempty"`
	Contents          *string        `json:"contents,omitempty" jsonschema:"complete UTF-8 text for write, including an empty string to create an empty file"`
	RequestKey        string         `json:"request_key,omitempty" jsonschema:"optional key of up to 128 bytes to replay the same write without creating another file"`
}

type UndoFileRequest struct {
	Token library.UndoToken `json:"undo_token" jsonschema:"undo token from a file action or history in this workspace"`
}

type RetryFileRequest struct {
	OperationID library.UndoToken `json:"operation_id" jsonschema:"operation ID of a cross-volume move or transfer replacement in this workspace"`
}

type FileRecoveryResult struct {
	Token library.UndoToken `json:"undo_token,omitempty"`
}

type FileRecoveryHistoryRequest struct {
	Limit         int    `json:"limit,omitempty" jsonschema:"page size from 1 to 100, default 40"`
	Cursor        string `json:"cursor,omitempty" jsonschema:"cursor from the preceding history page"`
	AvailableOnly bool   `json:"available_only,omitempty" jsonschema:"return only deletion receipts that still hold a recovery object"`
}

type FileOperationHistoryRequest struct {
	Limit         int               `json:"limit,omitempty" jsonschema:"page size from 1 to 100, default 40"`
	Cursor        string            `json:"cursor,omitempty" jsonschema:"cursor from the preceding operation history page"`
	AvailableOnly bool              `json:"available_only,omitempty" jsonschema:"return only receipts with an undo token"`
	OperationID   library.UndoToken `json:"operation_id,omitempty" jsonschema:"look up one receipt by exact ID without paging"`
}

func Start(session *library.Session, files *library.Files, providers *plugins.Host, writes bool) (*Server, error) {
	return StartWith(session, files, providers, writes, Options{})
}

func StartWith(session *library.Session, files *library.Files, providers *plugins.Host, writes bool, options Options) (*Server, error) {
	if err := options.resolveRemoteState(); err != nil {
		return nil, err
	}
	return startMCP(session.Context, session.Workspace.Name, options, func(server *Server) http.Handler {
		var identity *remoteIdentity
		if options.Remote != nil {
			value := remoteHostIdentity(options.Remote, session, server.Grant.Token)
			identity = &value
			server.StartupID = value.startup
		}
		route := newWorkspaceRoute(session, files, providers, writes, options, identity, true)
		server.refreshWorkspaceTools = route.refresh
		server.closeRoutes = route.close
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if identity != nil && remoteDiscover(w, r, *identity) {
				return
			}
			route.ServeHTTP(w, r)
		})
	})
}

func startMCP(ctx context.Context, workspace string, options Options, routes func(*Server) http.Handler) (*Server, error) {
	address := options.Listen
	if address == "" {
		address = "127.0.0.1:0"
	}
	if (options.Certificate == "") != (options.Key == "") {
		return nil, errors.New("configure both a TLS certificate and private key")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	secure := options.Certificate != "" && options.Key != ""
	var certificate tls.Certificate
	if secure {
		certificate, err = tls.LoadX509KeyPair(options.Certificate, options.Key)
		if err != nil {
			_ = listener.Close()
			return nil, err
		}
	}
	loopback := listener.Addr().(*net.TCPAddr).IP.IsLoopback()
	if !loopback && !secure && !options.AllowHTTP {
		_ = listener.Close()
		return nil, errors.New("non-loopback MCP requires a TLS certificate and key or explicit HTTP permission")
	}
	token := options.Token
	if token == "" {
		token = rand.Text()
	}
	endpointAddress := listener.Addr().String()
	if listener.Addr().(*net.TCPAddr).IP.IsUnspecified() {
		endpointAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	}
	server := &Server{
		Grant: Grant{
			Endpoint: "http://" + endpointAddress + "/mcp",
			Token:    token, Workspace: workspace,
		},
		done: make(chan struct{}), StartupID: rand.Text(),
	}
	if secure {
		server.Grant.Endpoint = strings.Replace(server.Grant.Endpoint, "http:", "https:", 1)
	}
	handler := routes(server)
	account := options.Remote.account(token)
	var stopQueued atomic.Bool
	server.http = &http.Server{
		ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192,
		BaseContext: func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			isMCPPath := r.URL.Path == "/mcp" || server.workspaceURLs && strings.HasPrefix(r.URL.Path, workspaceMCPPath)
			if !isMCPPath || !secure && loopback && r.Host != listener.Addr().String() || r.Header.Get("Origin") != "" {
				http.NotFound(w, r)
				return
			}
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(server.Grant.Token)) != 1 {
				http.Error(w, "Access token required", http.StatusUnauthorized)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
			var stopRequested atomic.Bool
			requestContext := library.WithCommandCaller(r.Context(), account, server.StartupID)
			r = r.WithContext(context.WithValue(requestContext, stopRequestKey{}, &stopRequested))
			var afterResponse func()
			r = r.WithContext(context.WithValue(r.Context(), afterResponseKey{}, &afterResponse))
			handler.ServeHTTP(w, r)
			if afterResponse != nil {
				if flush, ok := w.(http.Flusher); ok {
					flush.Flush()
				}
				go afterResponse()
			}
			if stopRequested.Load() && options.OnStop != nil && stopQueued.CompareAndSwap(false, true) {
				if flush, ok := w.(http.Flusher); ok {
					flush.Flush()
				}
				go options.OnStop()
			}
		}),
	}
	go func() {
		defer close(server.done)
		if secure {
			_ = server.http.Serve(tls.NewListener(listener, &tls.Config{
				Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12,
			}))
		} else {
			_ = server.http.Serve(listener)
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-server.done:
		}
	}()
	return server, nil
}

func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.http.Close()
		if s.closeRoutes != nil {
			s.closeRoutes()
		}
	})
	return s.closeErr
}

func (s *Server) RefreshWorkspaceTools() {
	if s.refreshWorkspaceTools != nil {
		s.refreshWorkspaceTools()
	}
}

type workspaceRoute struct {
	session *library.Session
	views   *library.ViewSessions
	handler http.Handler
	refresh func()
	close   func()
}

func (r *workspaceRoute) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	end, err := r.session.BeginWork()
	if err != nil {
		http.Error(w, "Workspace closed", http.StatusGone)
		return
	}
	defer end()
	r.refresh()
	r.handler.ServeHTTP(w, req.WithContext(library.WithViewSessions(req.Context(), r.views)))
}

func newWorkspaceRoute(session *library.Session, files *library.Files, providers *plugins.Host, writes bool,
	options Options, identity *remoteIdentity, withHostTools bool) *workspaceRoute {
	commands := newMCPCommands()
	var revision string
	if providers != nil {
		revision = providers.Revision()
	}
	register(commands, session, files, providers, options, writes)
	registerIgnoreTools(commands, session, options, writes)
	if writes && options.ChangeMount != nil {
		registerMounts(commands, options.ChangeMount)
	}
	registerBrowsing(commands, session, providers, options, writes)
	closeThumbnails := registerThumbnails(commands, session, options, identity)
	registerIcons(commands, options)
	if withHostTools {
		registerDesktopSettings(commands, options)
	}
	registerUnitySettings(commands, providers, options)
	registerProviderCatalog(commands, providers)
	views := &library.ViewSessions{}
	registerViewTools(commands, views, session, files)
	fileScope := fileViewScope{session: session}
	if options.Remote != nil {
		fileScope.stateDirectory = options.Remote.StateDirectory
	}
	if session.Catalog != nil {
		registerFileViewTools(commands, views, fileScope)
	}
	pluginCommands := registerPluginCommands(commands, session, providers, writes)
	explorer := registerExplorerTools(commands, fileScope, views, files, providers, options, writes)
	var workspace func()
	if options.WorkspaceTools != nil {
		workspace = options.WorkspaceTools(commands, session, files, providers, writes)
	}
	var registrations sync.Mutex
	route := &workspaceRoute{
		session: session, views: views, handler: mcpHandler(commands), close: closeThumbnails,
		refresh: func() {
			if providers != nil {
				registrations.Lock()
				defer registrations.Unlock()
				current := providers.Revision()
				if revision == current {
					return
				}
				revision = current
				views.RetireUnavailable(func(owner sdk.OwnerRef) bool {
					pkg, ok := providers.Find(owner.ProviderID)
					return ok && pkg.Generation == owner.Generation
				})
			}
			explorer()
			pluginCommands()
			if workspace != nil {
				workspace()
			}
		},
	}
	if withHostTools {
		changed := options.ProvidersChanged
		options.ProvidersChanged = func() {
			session.Refresh()
			route.refresh()
			if changed != nil {
				changed()
			}
		}
		registerProviders(commands, providers, options)
		registerStopHost(commands, options)
	}
	if identity != nil {
		transfers := newTransferBroker(session, files, options.Remote.StateDirectory)
		transfers.settings = options.Remote.transferSettings
		maintenance, stop := context.WithCancel(session.Context)
		go transfers.start(maintenance)
		route.close = sync.OnceFunc(func() {
			closeThumbnails()
			stop()
			transfers.close()
		})
		registerRemoteWorkspace(commands, *identity, transfers, providers, writes)
		if options.Remote.SFTP != nil {
			registerSFTPTransfers(commands, transfers, *identity, options.Remote.SFTP, writes)
		} else if !options.AllowHTTP || options.Certificate != "" {
			registerTransfers(commands, transfers, *identity, writes)
		}
		if withHostTools {
			registerRemoteHostStatus(commands, *identity, options)
			registerRemoteWorkspaceList(commands, *identity, func(context.Context) ([]remoteWorkspace, error) {
				name := session.Workspace.Name
				if options.Settings != nil {
					if current, ok := options.Settings.Lookup(session.Workspace.ID); ok {
						name = current.Name
					}
				}
				return []remoteWorkspace{{ID: identity.workspace, Name: name, Generation: identity.generation, Open: true}}, nil
			})
		}
	}
	return route
}

func newMCPCommands() *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: "gasset", Version: "1"}, nil)
}

func mcpHandler(commands *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return commands
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func registerStopHost(commands *mcp.Server, options Options) {
	if options.OnStop == nil || !options.Administration {
		return
	}
	mcp.AddTool(commands, &mcp.Tool{Name: "stop_host", Description: "Drain this host and stop its process."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]bool, error) {
			marker, ok := ctx.Value(stopRequestKey{}).(*atomic.Bool)
			if !ok {
				return nil, nil, errors.New("host stop requires an active HTTP request")
			}
			marker.Store(true)
			return nil, map[string]bool{"stopping": true}, nil
		})
}

func register(server *mcp.Server, session *library.Session, files *library.Files, providers *plugins.Host, options Options, writes bool) {
	mcp.AddTool(server, &mcp.Tool{Name: "workspace", Description: "Read the workspace granted to this client."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, library.Workspace, error) {
			workspace := session.Workspace
			if options.Settings != nil {
				if current, ok := options.Settings.Lookup(workspace.ID); ok {
					workspace.Name = current.Name
				}
			}
			return nil, workspace, nil
		})
	if writes && options.Settings != nil {
		mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.workspace.rename", Description: "Rename the workspace in this grant."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request struct {
				Name string `json:"name" jsonschema:"new workspace name"`
			}) (*mcp.CallToolResult, library.Workspace, error) {
				if err := ctx.Err(); err != nil {
					return nil, library.Workspace{}, err
				}
				if err := options.Settings.Rename(session.Workspace.ID, request.Name); err != nil {
					return nil, library.Workspace{}, err
				}
				if options.WorkspaceChanged != nil {
					options.WorkspaceChanged()
				}
				workspace, ok := options.Settings.Lookup(session.Workspace.ID)
				if !ok {
					return nil, library.Workspace{}, errors.New("workspace is no longer registered")
				}
				return nil, workspace, nil
			})
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_assets", Description: "Search indexed assets in the granted workspace."},
		func(ctx context.Context, _ *mcp.CallToolRequest, arguments ListRequest) (*mcp.CallToolResult, ListResult, error) {
			if arguments.Root != "" && !hasRoot(session.Workspace, arguments.Root) {
				return nil, ListResult{}, errors.New("root is outside the granted workspace")
			}
			limit := arguments.Limit
			if limit < 1 || limit > 256 {
				limit = 100
			}
			sort := library.DefaultSort()
			if arguments.Sort != nil {
				sort = *arguments.Sort
			}
			before := session.Status()
			var roots []string
			for _, root := range session.Workspace.Roots {
				roots = append(roots, root.ID)
			}
			query := library.Query{
				Scope:  session.Scope(),
				Roots:  roots,
				RootID: arguments.Root, Directory: arguments.Directory,
				Search: arguments.Search, Types: arguments.Types, Sort: sort, Limit: limit,
			}
			if err := query.SetExtensionFilters(arguments.Extensions); err != nil {
				return nil, ListResult{}, err
			}
			page, err := session.Catalog.ListPage(ctx, query, arguments.Cursor)
			if err != nil {
				return nil, ListResult{}, err
			}
			entries := make([]ListedAsset, 0, len(page.Entries))
			for _, row := range page.Entries {
				entries = append(entries, ListedAsset{Entry: row, Revision: revisionOf(row)})
			}
			status := session.Status()
			result := ListResult{Entries: entries, More: page.Cursor != "", Cursor: page.Cursor,
				Revision: page.Revision, Complete: page.Complete && !before.Running && !status.Running, Diagnostic: page.Diagnostic}
			if !result.Complete && status.Err != nil {
				result.Diagnostic = status.Err.Error()
			}
			return nil, result, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "providers", Description: "List available provider names."},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ProviderResult, error) {
			result := ProviderResult{Providers: []string{}}
			for _, provider := range providers.Packages() {
				if provider.Active() {
					result.Providers = append(result.Providers, provider.Name)
				}
			}
			return nil, result, nil
		})
	if writes && files != nil {
		mcp.AddTool(server, &mcp.Tool{Name: "file_action", Description: "Create folders or write new text files, rename, copy, move, or delete within the granted workspace. Delete stores the object in GAsset recovery storage."},
			func(ctx context.Context, _ *mcp.CallToolRequest, action ActionRequest) (*mcp.CallToolResult, library.Receipt, error) {
				request := library.FileRequest{
					Action: action.Action, Session: session, Directory: action.DestinationFolder, Name: action.Name, KeepBoth: action.KeepBoth,
					DirectoryIdentity: action.DirectoryIdentity,
				}
				createsEntry := action.Action == library.NewFolder || action.Action == library.Write
				if action.DirectoryIdentity != "" && action.Action != library.NewFolder {
					return nil, library.Receipt{}, errors.New("directory_identity is only available for folder creation")
				}
				if action.Action == library.Write {
					if action.Contents == nil {
						return nil, library.Receipt{}, errors.New("writing a file requires contents")
					}
					request.Contents = []byte(*action.Contents)
					request.RequestKey = action.RequestKey
				} else if action.RequestKey != "" {
					return nil, library.Receipt{}, errors.New("request_key is only available for write")
				}
				if createsEntry || action.Action == library.Copy || action.Action == library.Move {
					var ok bool
					request.DestinationRoot, ok = mountedRoot(session.Workspace, action.DestinationRoot)
					if !ok {
						return nil, library.Receipt{}, errors.New("destination root is outside the workspace")
					}
				}
				if !createsEntry {
					entry, err := session.Catalog.Find(ctx, action.SourceID)
					if err != nil {
						return nil, library.Receipt{}, err
					}
					if action.SourceRevision != revisionOf(entry) {
						if options.Remote != nil {
							return nil, library.Receipt{}, errors.New("stale_handle")
						}
						return nil, library.Receipt{}, errors.New("the asset revision changed; list assets again")
					}
					root, ok := mountedRoot(session.Workspace, entry.RootID)
					if !ok {
						return nil, library.Receipt{}, errors.New("source root is outside the workspace")
					}
					request.Source, request.SourceRoot = entry, root
					if options.Remote != nil {
						state := options.Remote.StateDirectory
						if !permitsRemoteMutation(session.Workspace, state, entry) ||
							action.Action == library.Rename && (!library.ValidName(action.Name) ||
								!permitsRemotePath(session.Workspace, state, entry.RootID, path.Join(path.Dir(entry.Relative), action.Name))) {
							return nil, library.Receipt{}, errors.New("permission_denied")
						}
					}
				}
				if options.Remote != nil && request.DestinationRoot.ID != "" {
					directory := action.DestinationFolder
					if directory == "." {
						directory = ""
					}
					name := action.Name
					if name == "" && !createsEntry {
						name = request.Source.Name
					}
					state := options.Remote.StateDirectory
					if !library.ValidName(name) ||
						!permitsRemotePath(session.Workspace, state, action.DestinationRoot, directory) ||
						!permitsRemotePath(session.Workspace, state, action.DestinationRoot, path.Join(directory, name)) {
						return nil, library.Receipt{}, errors.New("permission_denied")
					}
				}
				receipt, err := files.Execute(ctx, request)
				if options.Remote != nil && receipt.Path == "" && errors.Is(err, library.ErrConflict) {
					return nil, receipt, errors.New("already_exists")
				}
				return fileToolResult(session, receipt, err)
			})
		mcp.AddTool(server, &mcp.Tool{Name: "file_undo", Description: "Restore a recoverable deletion or reverse a guarded file action in this workspace using its undo token."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request UndoFileRequest) (*mcp.CallToolResult, library.Receipt, error) {
				receipt, err := files.Undo(ctx, session, request.Token)
				return fileToolResult(session, receipt, err)
			})
		mcp.AddTool(server, &mcp.Tool{Name: "file_retry", Description: "Continue a journaled cross-volume move or transfer replacement in the granted workspace."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request RetryFileRequest) (*mcp.CallToolResult, library.Receipt, error) {
				receipt, err := files.Retry(ctx, session, request.OperationID)
				return fileToolResult(session, receipt, err)
			})
		mcp.AddTool(server, &mcp.Tool{Name: "file_recovery_latest", Description: "Find the newest retained deletion in the granted workspace, including after reopening it."},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, FileRecoveryResult, error) {
				token, err := files.LastRecovery(ctx, session)
				if errors.Is(err, library.ErrUndoUnavailable) {
					err = nil
				}
				return nil, FileRecoveryResult{Token: token}, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "file_recovery_history", Description: "Page retained and restored deletion receipts in the granted workspace."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request FileRecoveryHistoryRequest) (*mcp.CallToolResult, library.RecoveryHistoryPage, error) {
				page, err := files.RecoveryHistory(ctx, session, request.Limit, request.Cursor, request.AvailableOnly)
				return nil, page, err
			})
		mcp.AddTool(server, &mcp.Tool{Name: "file_operation_history", Description: "Page durable file operation and deletion receipts in the granted workspace."},
			func(ctx context.Context, _ *mcp.CallToolRequest, request FileOperationHistoryRequest) (*mcp.CallToolResult, library.OperationHistoryPage, error) {
				if request.OperationID != "" {
					if request.Cursor != "" || request.Limit != 0 {
						return nil, library.OperationHistoryPage{}, errors.New("file operation lookup does not use paging")
					}
					page, err := files.OperationReceipt(ctx, session, request.OperationID, request.AvailableOnly)
					return nil, page, err
				}
				page, err := files.OperationHistory(ctx, session, request.Limit, request.Cursor, request.AvailableOnly)
				return nil, page, err
			})
	}
}

func permitsRemoteMutation(workspace library.Workspace, stateDirectory string, entry library.Entry) bool {
	if !permitsRemotePath(workspace, stateDirectory, entry.RootID, entry.Relative) || entry.Symlink {
		return false
	}
	if !entry.Directory {
		return true
	}
	root, ok := mountedRoot(workspace, entry.RootID)
	if !ok {
		return false
	}
	state, err := filepath.Rel(filepath.Join(root.Path, filepath.FromSlash(entry.Relative)), stateDirectory)
	return err != nil || !filepath.IsLocal(state)
}

func fileToolResult(session *library.Session, receipt library.Receipt, err error) (*mcp.CallToolResult, library.Receipt, error) {
	if err == nil || receipt.Path != "" || receipt.PublicationPending {
		session.Refresh()
	}
	if err != nil && (receipt.Path != "" || receipt.OperationID != "") {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, receipt, nil
	}
	return nil, receipt, err
}

func revisionOf(entry library.Entry) string {
	return fmt.Sprintf("%d:%d:%t", entry.Modified, entry.Size, entry.Directory)
}

func hasRoot(workspace library.Workspace, id string) bool {
	_, ok := mountedRoot(workspace, id)
	return ok
}

func mountedRoot(workspace library.Workspace, id string) (library.Root, bool) {
	index := slices.IndexFunc(workspace.Roots, func(root library.Root) bool { return root.ID == id })
	if index < 0 {
		return library.Root{}, false
	}
	return workspace.Roots[index], true
}
