// Package remote connects to a GAsset resource server over its MCP interface.
package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/ssh"
)

const (
	protocol   = "2026-07-28"
	maxMessage = 512 * 1024
	PageSize   = 40
)

var (
	ErrPermission       = errors.New("remote permission denied")
	ErrStale            = errors.New("remote session changed; reconnect to this server")
	ErrProtocol         = errors.New("invalid remote MCP reply")
	ErrTransferConflict = errors.New("the destination already contains a file with this name")
)

type Identity struct {
	ServerID      string `json:"server_id"`
	AccountID     string `json:"account_id"`
	GrantRevision string `json:"grant_revision"`
	StartupID     string `json:"startup_id"`
}

type Workspace struct {
	ID         string `json:"workspace_id"`
	Name       string `json:"name"`
	Generation string `json:"generation"`
	Open       bool   `json:"open"`
	MCPPath    string `json:"mcp_path,omitempty"`
}

type Root struct {
	ID           string   `json:"root_id"`
	Name         string   `json:"name"`
	State        string   `json:"state"`
	AllowedPaths []string `json:"allowed_paths"`
}

type Entry struct {
	Type     library.FileType `json:"type,omitzero"`
	Kind     string           `json:"kind"`
	Name     string           `json:"name"`
	Path     string           `json:"path"`
	Bytes    int64            `json:"bytes"`
	AssetID  int64            `json:"asset_id,omitempty"`
	Revision string           `json:"revision,omitempty"`
}

type Page struct {
	Entries    []Entry `json:"entries"`
	HasMore    bool    `json:"has_more"`
	Complete   bool    `json:"complete"`
	Sortable   bool    `json:"sortable"`
	NewFolder  bool    `json:"new_folder,omitempty"`
	Filterable bool    `json:"filterable,omitempty"`
	Revision   int64   `json:"catalog_revision,omitempty"`
}

type Client struct {
	endpoint              string
	key                   string
	identity              Identity
	transport             *http.Client
	sftpMu                sync.Mutex
	sftpKey               ssh.Signer
	sftpCertificate       *ssh.Certificate
	sftpReference         string
	sftpHostPin           string
	recoveryDirectoryPath string
}

func Connect(ctx context.Context, address, key string, expected Identity) (*Client, []Workspace, error) {
	endpoint, err := endpointURL(address)
	if err != nil {
		return nil, nil, err
	}
	return connect(ctx, endpoint, key, expected, false)
}

// ConnectLocal connects to the authenticated loopback listener owned by this client.
func ConnectLocal(ctx context.Context, address, key string, expected Identity) (*Client, []Workspace, error) {
	endpoint, err := url.Parse(address)
	if err != nil {
		return nil, nil, err
	}
	ip, err := netip.ParseAddr(endpoint.Hostname())
	if err != nil || !ip.IsLoopback() || endpoint.Scheme != "http" || endpoint.Port() == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, nil, errors.New("the local MCP endpoint must use a loopback address")
	}
	return connect(ctx, endpoint, key, expected, true)
}

func connect(ctx context.Context, endpoint *url.URL, key string, expected Identity, local bool) (*Client, []Workspace, error) {
	key = strings.TrimSpace(key)
	if !validConnectionKey(key) {
		return nil, nil, errors.New("invalid remote MCP key")
	}
	transport, err := httpClient(endpoint.Scheme == "https")
	if err != nil {
		return nil, nil, err
	}
	if local {
		transport.Transport.(*http.Transport).Proxy = nil
	}
	client := &Client{endpoint: endpoint.String(), key: key, transport: transport}
	client.identity.ServerID, client.identity.AccountID = expected.ServerID, expected.AccountID
	var discovery struct {
		Identity
		Metadata map[string]json.RawMessage `json:"_meta"`
		Versions []string                   `json:"supportedVersions"`
	}
	if err := client.post(ctx, "server/discover", "", Workspace{}, struct{}{}, &discovery); err != nil {
		client.Close()
		return nil, nil, err
	}
	if err := json.Unmarshal(discovery.Metadata["gasset.framework/startup_id"], &discovery.StartupID); err != nil ||
		discovery.ServerID == "" || discovery.AccountID == "" || discovery.StartupID == "" ||
		discovery.GrantRevision == "" || !slices.Contains(discovery.Versions, protocol) {
		client.Close()
		return nil, nil, ErrProtocol
	}
	if (expected.ServerID != "" && discovery.ServerID != expected.ServerID) ||
		(expected.AccountID != "" && discovery.AccountID != expected.AccountID) ||
		(expected.StartupID != "" && discovery.StartupID != expected.StartupID) {
		client.Close()
		return nil, nil, ErrPermission
	}
	client.identity = discovery.Identity
	workspaces, err := client.Workspaces(ctx)
	if err != nil {
		client.Close()
		return nil, nil, err
	}
	return client, workspaces, nil
}

func (c *Client) Workspaces(ctx context.Context) ([]Workspace, error) {
	var result struct {
		Workspaces *[]Workspace `json:"workspaces"`
	}
	if err := c.tool(ctx, "workspace.list", Workspace{}, struct{}{}, &result); err != nil {
		return nil, err
	}
	if result.Workspaces == nil {
		return nil, ErrProtocol
	}
	for _, workspace := range *result.Workspaces {
		if workspace.ID == "" || workspace.Open && !validGeneration(workspace.Generation) {
			return nil, ErrProtocol
		}
	}
	return *result.Workspaces, nil
}

func (c *Client) Address() string    { return c.endpoint }
func (c *Client) Identity() Identity { return c.identity }
func (c *Client) Close()             { c.transport.CloseIdleConnections() }

func (c *Client) OpenWorkspace(ctx context.Context, id string) (Workspace, error) {
	var workspace Workspace
	err := c.tool(ctx, "workspace.open", Workspace{}, map[string]string{"workspace_id": id}, &workspace)
	if err == nil && (workspace.ID != id || checkWorkspace(workspace) != nil) {
		err = ErrProtocol
	}
	return workspace, err
}

// Tools discovers the standard MCP tools in the selected scope.
func (c *Client) Tools(ctx context.Context, workspace Workspace) ([]*mcp.Tool, error) {
	if workspace.ID != "" {
		if err := checkWorkspace(workspace); err != nil {
			return nil, err
		}
	}
	cursor := ""
	var tools []*mcp.Tool
	for range 32 {
		var result mcp.ListToolsResult
		if err := c.post(ctx, "tools/list", "", workspace, cursor, &result); err != nil {
			return nil, err
		}
		tools = append(tools, result.Tools...)
		if result.NextCursor == "" {
			return tools, nil
		}
		if result.NextCursor == cursor {
			break
		}
		cursor = result.NextCursor
	}
	return nil, ErrProtocol
}

func (c *Client) Roots(ctx context.Context, workspace Workspace) ([]Root, error) {
	if err := checkWorkspace(workspace); err != nil {
		return nil, err
	}
	var status struct {
		Roots *[]Root `json:"directories"`
	}
	if err := c.tool(ctx, "workspace.status", workspace, struct{}{}, &status); err != nil {
		return nil, err
	}
	if status.Roots == nil {
		return nil, ErrProtocol
	}
	var roots []Root
	for _, root := range *status.Roots {
		if root.ID == "" || root.State != "online" {
			continue
		}
		root.AllowedPaths = append([]string(nil), root.AllowedPaths...)
		j := 0
		for _, allowed := range root.AllowedPaths {
			if cleanRelative(allowed) {
				root.AllowedPaths[j] = allowed
				j++
			}
		}
		if j > 0 {
			root.AllowedPaths = root.AllowedPaths[:j]
			roots = append(roots, root)
		}
	}
	return roots, nil
}

func (c *Client) Browse(ctx context.Context, workspace Workspace, root Root, directory, search string, offset int) (Page, error) {
	return c.BrowseSorted(ctx, workspace, root, directory, search, offset, library.DefaultSort())
}

func (c *Client) BrowseSorted(ctx context.Context, workspace Workspace, root Root, directory, search string, offset int, sort library.SortSpec,
	extensions ...string) (Page, error) {
	if err := checkWorkspace(workspace); err != nil {
		return Page{}, err
	}
	if root.ID == "" || !root.Contains(directory) {
		return Page{}, ErrPermission
	}
	if offset < 0 {
		return Page{}, errors.New("invalid remote page offset")
	}
	args := map[string]any{"root_id": root.ID, "path": directory, "search": search, "offset": offset,
		"limit": PageSize, "folders_first": sort.FoldersFirst}
	if sort != library.DefaultSort() {
		args["sort"] = sort
	}
	if len(extensions) != 0 {
		args["extensions"] = extensions
	}
	var result Page
	if err := c.tool(ctx, "resource.browse", workspace, args, &result); err != nil {
		return Page{}, err
	}
	if len(result.Entries) > PageSize {
		return Page{}, ErrProtocol
	}
	for _, entry := range result.Entries {
		if entry.Name == "" || !root.Contains(entry.Path) || (entry.Kind != "directory" && entry.Kind != "file") {
			return Page{}, ErrProtocol
		}
	}
	return result, nil
}

func (r Root) Contains(directory string) bool {
	if !cleanRelative(directory) {
		return false
	}
	for _, base := range r.AllowedPaths {
		if cleanRelative(base) && (base == "" || directory == base || strings.HasPrefix(directory, base+"/")) {
			return true
		}
	}
	return false
}

func cleanRelative(directory string) bool {
	return directory == "" || (directory != "." && directory != ".." && !path.IsAbs(directory) &&
		!strings.HasPrefix(directory, "../") && !strings.ContainsAny(directory, "\\\x00") && path.Clean(directory) == directory)
}

func validGeneration(generation string) bool {
	value, err := strconv.ParseUint(generation, 10, 64)
	return err == nil && value > 0
}

func checkWorkspace(workspace Workspace) error {
	if workspace.ID == "" || !workspace.Open || !validGeneration(workspace.Generation) {
		return ErrStale
	}
	return nil
}

func endpointURL(address string) (*url.URL, error) {
	address = strings.TrimSpace(address)
	parsed, err := url.Parse(address)
	if err != nil || len(address) > 1024 || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" ||
		strings.ContainsAny(address, "\r\n\t\x00") ||
		parsed.User != nil || strings.Contains(address, "#") || parsed.RawQuery != "" || parsed.ForceQuery {
		return nil, errors.New("enter an HTTP or HTTPS MCP address without credentials, query or fragment")
	}
	return parsed, nil
}

func isMCPKey(key string) bool {
	if len(key) != 97 || key[32] != '.' || key != strings.ToLower(key) {
		return false
	}
	_, first := hex.DecodeString(key[:32])
	_, second := hex.DecodeString(key[33:])
	return first == nil && second == nil
}

func validConnectionKey(key string) bool {
	if isMCPKey(key) {
		return true
	}
	return len(key) >= 24 && len(key) <= 256 && strings.IndexFunc(key, func(character rune) bool {
		return !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || strings.ContainsRune("-._~+/=", character))
	}) < 0
}

func httpClient(secure bool) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if certificatePath := os.Getenv("SSL_CERT_FILE"); secure && certificatePath != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		certificate, err := os.ReadFile(certificatePath)
		if err != nil || !roots.AppendCertsFromPEM(certificate) {
			return nil, errors.New("could not load the configured TLS certificate file")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: 35 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

type toolReply struct {
	Error      bool            `json:"isError"`
	Structured json.RawMessage `json:"structuredContent"`
	Content    []struct {
		Text string `json:"text"`
	} `json:"content"`
}

func (c *Client) tool(ctx context.Context, name string, workspace Workspace, arguments, output any) error {
	return c.CallTool(ctx, "gasset.framework."+name, workspace, arguments, output)
}

// CallTool invokes a discovered tool by its full ID.
func (c *Client) CallTool(ctx context.Context, name string, workspace Workspace, arguments, output any) error {
	return c.CallOwnedTool(ctx, name, workspace, "", arguments, output)
}

// CallOwnedTool carries the discovered activation generation for a provider binding.
func (c *Client) CallOwnedTool(ctx context.Context, name string, workspace Workspace, generation string, arguments, output any) error {
	if workspace.ID != "" {
		if err := checkWorkspace(workspace); err != nil {
			return err
		}
	}
	var result toolReply
	if err := c.postScoped(ctx, "tools/call", name, workspace, generation, arguments, &result); err != nil {
		return err
	}
	if result.Error {
		var problem struct {
			Code    string          `json:"code"`
			Receipt json.RawMessage `json:"receipt"`
		}
		if json.Unmarshal(result.Structured, &problem) != nil && len(result.Content) > 0 {
			problem.Code = result.Content[0].Text
		}
		if (name == "gasset.framework.transfer.upload_commit" || name == "gasset.framework.transfer.sftp_upload_commit" ||
			name == "gasset.framework.transfer.sftp_move_finalize") && len(problem.Receipt) != 0 {
			if err := readObject(problem.Receipt, output); err != nil {
				return err
			}
		}
		return remoteError(problem.Code)
	}
	if len(result.Structured) == 0 || json.Unmarshal(result.Structured, output) != nil {
		return ErrProtocol
	}
	return nil
}

func (c *Client) post(ctx context.Context, method, name string, workspace Workspace, arguments, output any) error {
	return c.postScoped(ctx, method, name, workspace, "", arguments, output)
}

func (c *Client) postScoped(ctx context.Context, method, name string, workspace Workspace, generation string, arguments, output any) error {
	const requestID = 1
	scope := map[string]string{"kind": "application"}
	if workspace.ID != "" {
		scope = map[string]string{"kind": "workspace", "workspace_id": workspace.ID, "generation": workspace.Generation}
	}
	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion": protocol, "io.modelcontextprotocol/clientCapabilities": struct{}{},
		"gasset.framework/scope": scope, "gasset.framework/server_id": c.identity.ServerID,
		"gasset.framework/account_id": c.identity.AccountID, "gasset.framework/startup_id": c.identity.StartupID,
		"gasset.framework/grant_revision": c.identity.GrantRevision,
	}
	if generation != "" {
		meta[sdk.ProviderGenerationMeta] = generation
	}
	params := map[string]any{"_meta": meta}
	if name != "" {
		params["name"], params["arguments"] = name, arguments
	} else if cursor, ok := arguments.(string); method == "tools/list" && ok && cursor != "" {
		params["cursor"] = cursor
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": requestID, "method": method, "params": params})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := c.transport.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrPermission
	default:
		return fmt.Errorf("remote MCP returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxMessage+1))
	if err != nil {
		return err
	}
	if len(data) > maxMessage {
		return errors.New("remote MCP reply exceeded 512 KiB")
	}
	var reply struct {
		Version string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Version != "2.0" || reply.ID != requestID {
		return ErrProtocol
	}
	if reply.Error != nil {
		if reply.Error.Code == -32022 {
			return errors.New("remote MCP protocol versions are incompatible")
		}
		return remoteError(reply.Error.Message)
	}
	return readObject(reply.Result, output)
}

func readObject(data json.RawMessage, output any) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, output) != nil {
		return ErrProtocol
	}
	return nil
}

func remoteError(code string) error {
	switch code {
	case "Permission denied", "permission_denied":
		return ErrPermission
	case "stale_session", "stale_handle":
		return ErrStale
	case "already_exists", "file_exists", "destination_exists", "conflict":
		return ErrTransferConflict
	case "invalid_request", "path_too_long", "not_repository", "version_conflict", "invalid_state", "storage_error", "file_missing",
		"resource_exhausted", "request_conflict", "receipt_missing", "stale_owner", "stale_view", "stale_preview",
		"svn_client_unavailable", "svn_unreachable", "svn_authentication", "svn_out_of_date",
		"svn_command_failed", "svn_resource_limit":
		return errors.New(code)
	default:
		// Remote error messages are untrusted and can contain credential text.
		return errors.New("the remote MCP operation failed")
	}
}
