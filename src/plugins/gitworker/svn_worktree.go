package gitworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	svnXMLBytes    = 16 << 20
	svnTextBytes   = 80 << 10
	svnMaxTargets  = 256
	svnStatusLimit = 1200
)

const (
	svnCommandFailed  sdk.GitError = "svn_command_failed"
	svnUnreachable    sdk.GitError = "svn_unreachable"
	svnAuthentication sdk.GitError = "svn_authentication"
	svnOutOfDate      sdk.GitError = "svn_out_of_date"
	svnResourceLimit  sdk.GitError = "svn_resource_limit"
)

func svnCommand(ctx context.Context, dir string, limit int, args ...string) ([]byte, error) {
	size := 0
	for _, arg := range args {
		size += 2*len(arg) + 3
	}
	if size > 30_000 {
		return nil, sdk.GitPathTooLong
	}
	ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "svn", append([]string{"--non-interactive"}, args...)...)
	configureGitProcess(cmd)
	cmd.Dir = dir
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "LC_ALL", "LC_MESSAGES", "LC_CTYPE", "LANGUAGE":
		default:
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "LC_MESSAGES=C", "LANGUAGE=C")
	switch runtime.GOOS {
	case "darwin":
		cmd.Env = append(cmd.Env, "LC_CTYPE=UTF-8")
	case "linux":
		cmd.Env = append(cmd.Env, "LC_CTYPE=C.UTF-8")
	}
	cmd.WaitDelay = 2 * time.Second
	out, diagnostics := gitOutput{limit: limit}, gitOutput{limit: 8192}
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	body := out.Bytes()
	if ctx.Err() != nil {
		return body, ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, sdk.SvnClientUnavailable
	}
	if out.full {
		return body, svnResourceLimit
	}
	if err != nil {
		return body, svnCommandError(diagnostics.String())
	}
	return body, nil
}

func svnCommandError(diagnostics string) error {
	switch {
	case strings.Contains(diagnostics, "E170001"), strings.Contains(diagnostics, "E215004"),
		strings.Contains(diagnostics, "E230001"), strings.Contains(diagnostics, "E175013"):
		return svnAuthentication
	case strings.Contains(diagnostics, "E170013"), strings.Contains(diagnostics, "E730061"),
		strings.Contains(diagnostics, "E670002"):
		return svnUnreachable
	case strings.Contains(diagnostics, "E155011"), strings.Contains(diagnostics, "E160028"):
		return svnOutOfDate
	case strings.Contains(diagnostics, "E155007"), strings.Contains(diagnostics, "E155036"):
		return sdk.GitNotRepository
	case strings.Contains(diagnostics, "W160013"), strings.Contains(diagnostics, "E160013"),
		strings.Contains(diagnostics, "W155010"), strings.Contains(diagnostics, "E155010"),
		strings.Contains(diagnostics, "E195012"):
		return sdk.GitMissing
	default:
		return svnCommandFailed
	}
}

type svnInfo struct {
	Kind        string `xml:"kind,attr"`
	Revision    string `xml:"revision,attr"`
	URL         string `xml:"url"`
	Relative    string `xml:"relative-url"`
	UUID        string `xml:"repository>uuid"`
	RootURL     string `xml:"repository>root"`
	WCRoot      string `xml:"wc-info>wcroot-abspath"`
	Schedule    string `xml:"wc-info>schedule"`
	CopyFromURL string `xml:"wc-info>copy-from-url"`
	CopyFromRev string `xml:"wc-info>copy-from-rev"`
}

type svnWorkingCopy struct {
	dir      string
	identity string
	info     svnInfo
}

func svnInfoFor(ctx context.Context, dir, target string) (svnInfo, error) {
	body, err := svnCommand(ctx, dir, 128<<10, "info", "--xml", "--", target)
	if err != nil {
		return svnInfo{}, err
	}
	var result struct {
		Entries []svnInfo `xml:"entry"`
	}
	if xml.Unmarshal(body, &result) != nil || len(result.Entries) != 1 {
		return svnInfo{}, svnCommandFailed
	}
	return result.Entries[0], nil
}

func openSVN(ctx context.Context, request sdk.RepositoryRequest, inspecting bool) (svnWorkingCopy, error) {
	var copy svnWorkingCopy
	if request.SVN == nil || !filepath.IsAbs(request.Root) {
		return copy, sdk.GitInvalidPath
	}
	dir := filepath.Clean(request.Root)
	if !svnMounted(dir, request.SVN.Roots) {
		return copy, sdk.GitPermission
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return copy, sdk.GitMissing
	}
	defer root.Close()
	marker, err := root.Lstat(".svn")
	if err != nil || !marker.IsDir() {
		return copy, sdk.GitNotRepository
	}
	db, err := root.Lstat(filepath.Join(".svn", "wc.db"))
	if err != nil || !db.Mode().IsRegular() {
		return copy, sdk.GitNotRepository
	}
	info, err := svnInfoFor(ctx, dir, svnLocal("."))
	if err != nil {
		return copy, err
	}
	if !sameSVNPath(info.WCRoot, dir) || info.UUID == "" || info.RootURL == "" || info.Kind != "dir" {
		return copy, sdk.GitNotRepository
	}
	if err := authorizeSVNRepository(info, request.SVN.Roots); err != nil {
		return copy, err
	}
	identity, err := svnIdentity(root, marker, info)
	if err != nil {
		return copy, err
	}
	if !inspecting && identity != request.Identity {
		return copy, sdk.GitVersionConflict
	}
	return svnWorkingCopy{dir, identity, info}, ctx.Err()
}

func svnIdentity(root *os.Root, marker fs.FileInfo, info svnInfo) (string, error) {
	working, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer working.Close()
	admin, err := root.Open(".svn")
	if err != nil {
		return "", err
	}
	defer admin.Close()
	state, err := admin.Stat()
	if err != nil || !os.SameFile(marker, state) {
		return "", sdk.GitVersionConflict
	}
	workingID, err := library.FileIdentity(working)
	if err != nil {
		return "", err
	}
	adminID, err := library.FileIdentity(admin)
	if err != nil {
		return "", err
	}
	return svnDigest(workingID, adminID, info.UUID, info.RootURL), nil
}

func svnDigest(values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return hex.EncodeToString(sum[:])
}

func sameSVNPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func svnMounted(path string, roots []string) bool {
	physical, err := filepath.EvalSymlinks(path)
	if err != nil || !sameSVNPath(physical, path) {
		return false
	}
	for _, root := range roots {
		if relative, err := filepath.Rel(root, physical); err == nil && filepath.IsLocal(relative) {
			return true
		}
	}
	return false
}

func authorizeSVNRepository(info svnInfo, roots []string) error {
	repository, err := url.Parse(info.RootURL)
	if err != nil || repository.Opaque != "" || repository.RawQuery != "" || repository.Fragment != "" ||
		hasSVNPassword(repository) || !strings.HasPrefix(repository.Path, "/") {
		return sdk.GitPermission
	}
	switch repository.Scheme {
	case "http", "https", "svn", "svn+ssh":
		if repository.Host == "" {
			return sdk.GitPermission
		}
	case "file":
		path := filepath.FromSlash(repository.Path)
		if runtime.GOOS == "windows" && len(path) > 2 && path[2] == ':' {
			path = path[1:]
		}
		if repository.User != nil || repository.Host != "" && repository.Host != "localhost" || !svnMounted(path, roots) {
			return sdk.GitPermission
		}
	default:
		return sdk.GitPermission
	}
	relative, err := url.PathUnescape(strings.TrimPrefix(info.Relative, "^/"))
	if info.Relative == "^/" {
		relative = "."
	}
	if err != nil || !strings.HasPrefix(info.Relative, "^/") || !validSVNPath(relative) ||
		!sameSVNURL(info.URL, svnURL(info.RootURL, relative)) {
		return sdk.GitPermission
	}
	return nil
}

func sameSVNURL(a, b string) bool {
	left, leftErr := url.Parse(a)
	right, rightErr := url.Parse(b)
	return leftErr == nil && rightErr == nil && !hasSVNPassword(left) && !hasSVNPassword(right) &&
		left.User.Username() == right.User.Username() &&
		left.Scheme == right.Scheme && left.Host == right.Host && left.Path == right.Path &&
		left.RawQuery == "" && left.Fragment == ""
}

func hasSVNPassword(address *url.URL) bool {
	_, exists := address.User.Password()
	return exists
}

func publicSVNURL(address string) string {
	value, err := url.Parse(address)
	if err != nil {
		return ""
	}
	value.User = nil
	return value.String()
}

func svnURL(base, path string) string {
	if path == "." {
		return base
	}
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(parts[i]), "@", "%40")
	}
	return strings.TrimRight(base, "/") + "/" + strings.Join(parts, "/")
}

func svnLocal(path string) string {
	return filepath.FromSlash(path) + "@"
}

func validSVNPath(path string) bool {
	if !fs.ValidPath(path) || len(path) > 4096 || !utf8.ValidString(path) ||
		!filepath.IsLocal(filepath.FromSlash(path)) || strings.ContainsAny(path, "\\\x00\r\n") {
		return false
	}
	for component := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(component, ".svn") {
			return false
		}
	}
	return true
}

// verifyPath walks existing parents without following links or crossing into a
// nested checkout. Missing parents can belong to a scheduled deletion.
func (w svnWorkingCopy) verifyPath(relative string) error {
	if !validSVNPath(relative) {
		return sdk.GitInvalidPath
	}
	if relative == "." {
		return nil
	}
	root, err := os.OpenRoot(w.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	path := ""
	for part := range strings.SplitSeq(relative, "/") {
		path = filepath.Join(path, part)
		info, err := root.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			if filepath.ToSlash(path) != relative {
				return sdk.GitPermission
			}
			return nil
		}
		if _, err := root.Lstat(filepath.Join(path, ".svn")); !errors.Is(err, fs.ErrNotExist) {
			return sdk.GitPermission
		}
	}
	return nil
}

func inspectSVN(ctx context.Context, _ *mcp.CallToolRequest, request sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.SvnInspection, error) {
	working, err := openSVN(ctx, request, true)
	return nil, sdk.SvnInspection{Identity: working.identity}, err
}
