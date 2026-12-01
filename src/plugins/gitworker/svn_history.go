package gitworker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func unescapeSVNLocation(value string) string {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return value
	}
	return decoded
}

func (w svnWorkingCopy) repositoryPath() string {
	if w.info.Relative == "^/" {
		return "."
	}
	return unescapeSVNLocation(strings.TrimPrefix(w.info.Relative, "^/"))
}

type svnLayout struct {
	prefix []string
	suffix []string
}

func workingSVNLayout(relative string) (svnLayout, bool) {
	parts := strings.Split(relative, "/")
	for index, part := range parts {
		switch part {
		case "trunk":
			return svnLayout{parts[:index], parts[index+1:]}, true
		case "branches", "tags":
			if index+1 < len(parts) {
				return svnLayout{parts[:index], parts[index+2:]}, true
			}
		}
	}
	return svnLayout{}, false
}

func (layout svnLayout) location(group, child string) string {
	parts := append(slices.Clone(layout.prefix), group)
	if child != "" {
		parts = append(parts, child)
	}
	return strings.Join(append(parts, layout.suffix...), "/")
}

func (layout svnLayout) contains(relative string) bool {
	parts := strings.Split(relative, "/")
	count := len(layout.prefix)
	if len(parts) <= count || !slices.Equal(parts[:count], layout.prefix) {
		return false
	}
	switch parts[count] {
	case "trunk":
		return slices.Equal(parts[count+1:], layout.suffix)
	case "branches", "tags":
		return len(parts) > count+1 && slices.Equal(parts[count+2:], layout.suffix)
	}
	return false
}

func (w svnWorkingCopy) scopeID(relative string) string {
	return svnDigest(w.identity, relative)[:16] + "." + base64.RawURLEncoding.EncodeToString([]byte(relative))
}

func (w svnWorkingCopy) scope(id string) (string, error) {
	current := w.repositoryPath()
	if id == "" || id == "current" {
		return current, nil
	}
	_, encoded, ok := strings.Cut(id, ".")
	if !ok || len(encoded) > 5500 {
		return "", sdk.GitInvalidPath
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	relative := string(decoded)
	layout, recognized := workingSVNLayout(current)
	if err != nil || !validSVNPath(relative) || id != w.scopeID(relative) ||
		relative != current && (!recognized || !layout.contains(relative)) {
		return "", sdk.GitInvalidPath
	}
	return relative, nil
}

func svnScopes(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.SvnScopes, error) {
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, sdk.SvnScopes{}, err
	}
	value := sdk.SvnScopes{Scopes: []sdk.SvnScope{{ID: "current", Location: w.location(), Kind: "current"}}}
	layout, ok := workingSVNLayout(w.repositoryPath())
	if !ok {
		return nil, value, nil
	}
	appendScope := func(relative, kind string, verify bool) error {
		if len(value.Scopes) >= 128 || !validSVNPath(relative) {
			return nil
		}
		if verify {
			if _, err := w.scopeInfo(ctx, relative); err != nil {
				if errors.Is(err, sdk.GitMissing) {
					return nil
				}
				return err
			}
		}
		value.Scopes = append(value.Scopes, sdk.SvnScope{ID: w.scopeID(relative), Location: relative, Kind: kind})
		return nil
	}
	if err := appendScope(layout.location("trunk", ""), "trunk", true); err != nil {
		return nil, value, err
	}
	for _, group := range []string{"branches", "tags"} {
		directory := strings.Join(append(slices.Clone(layout.prefix), group), "/")
		body, err := svnCommand(ctx, w.dir, 256<<10, "list", "--xml", "--depth", "immediates", "--", svnURL(w.info.RootURL, directory)+"@HEAD")
		if errors.Is(err, sdk.GitMissing) {
			continue
		}
		if err != nil {
			return nil, value, err
		}
		var entries struct {
			Items []struct {
				Kind string `xml:"kind,attr"`
				Name string `xml:"name"`
			} `xml:"list>entry"`
		}
		if xml.Unmarshal(body, &entries) != nil {
			return nil, value, svnCommandFailed
		}
		for _, item := range entries.Items {
			if item.Kind != "dir" || strings.Contains(item.Name, "/") || len(value.Scopes) >= 128 {
				continue
			}
			if err := appendScope(layout.location(group, item.Name), strings.TrimSuffix(group, "s"), len(layout.suffix) != 0); err != nil {
				return nil, value, err
			}
		}
	}
	return nil, value, ctx.Err()
}

func (w svnWorkingCopy) scopeInfo(ctx context.Context, relative string) (svnInfo, error) {
	expected := svnURL(w.info.RootURL, relative)
	info, err := svnInfoFor(ctx, w.dir, expected+"@HEAD")
	if err != nil {
		return info, err
	}
	if info.UUID != w.info.UUID || info.Kind != "dir" || !sameSVNURL(info.URL, expected) ||
		!sameSVNURL(info.RootURL, w.info.RootURL) {
		return info, sdk.GitPermission
	}
	return info, nil
}

type svnLogPath struct {
	Path       string `xml:",chardata"`
	Action     string `xml:"action,attr"`
	Kind       string `xml:"kind,attr"`
	Properties string `xml:"prop-mods,attr"`
	CopyPath   string `xml:"copyfrom-path,attr"`
	CopyRev    int64  `xml:"copyfrom-rev,attr"`
}

type svnLogEntry struct {
	Revision int64        `xml:"revision,attr"`
	Author   string       `xml:"author"`
	Date     time.Time    `xml:"date"`
	Message  string       `xml:"msg"`
	Paths    []svnLogPath `xml:"paths>path"`
}

func (w svnWorkingCopy) log(ctx context.Context, relative string, peg int64, args ...string) ([]svnLogEntry, error) {
	command := append([]string{"log", "--xml", "--stop-on-copy"}, args...)
	command = append(command, "--", svnURL(w.info.RootURL, relative)+"@"+strconv.FormatInt(peg, 10))
	body, err := svnCommand(ctx, w.dir, svnXMLBytes, command...)
	if err != nil {
		return nil, err
	}
	var result struct {
		Entries []svnLogEntry `xml:"logentry"`
	}
	if xml.Unmarshal(body, &result) != nil {
		return nil, svnCommandFailed
	}
	return result.Entries, nil
}

func svnHistory(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.History, error) {
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, sdk.History{}, err
	}
	value, err := w.history(ctx, in.SVN.Scope, in.Cursor, in.Limit)
	return nil, value, err
}

func (w svnWorkingCopy) history(ctx context.Context, scope, cursor string, limit *int) (sdk.History, error) {
	history := sdk.History{Commits: []sdk.Commit{}}
	relative, err := w.scope(scope)
	if err != nil {
		return history, err
	}
	count := 40
	if limit != nil {
		count = *limit
	}
	if count < 1 || count > 100 {
		return history, sdk.GitInvalidPath
	}
	key := svnDigest(w.identity, w.info.URL, relative)[:20]
	var upper, start int64
	if cursor == "" {
		info, err := w.scopeInfo(ctx, relative)
		if err != nil {
			return history, err
		}
		upper = svnRevision(info.Revision)
		start = upper
	} else {
		parts := strings.Split(cursor, ".")
		if len(parts) != 3 || parts[0] != key {
			return history, sdk.GitVersionConflict
		}
		upper, start = svnRevision(parts[1]), svnRevision(parts[2])
		if upper < 1 || start < 1 || start > upper {
			return history, sdk.GitInvalidPath
		}
	}
	history.Head = strconv.FormatInt(upper, 10)
	history.Revision = key + "." + history.Head
	if start < 1 {
		return history, nil
	}
	entries, err := w.log(ctx, relative, upper, "-r", strconv.FormatInt(start, 10)+":1", "--limit", strconv.Itoa(count+1))
	if err != nil {
		return history, err
	}
	for _, entry := range entries[:min(count, len(entries))] {
		revision := strconv.FormatInt(entry.Revision, 10)
		subject, _, _ := strings.Cut(entry.Message, "\n")
		history.Commits = append(history.Commits, sdk.Commit{Hash: revision, OID: revision, ShortOID: "r" + revision,
			Subject: svnText(subject, 512), Author: svnText(entry.Author, 256),
			Date: entry.Date.Format("2006-01-02"), Time: entry.Date.Format(time.RFC3339)})
	}
	if len(entries) > count && entries[count-1].Revision > 1 {
		history.Cursor = history.Revision + "." + strconv.FormatInt(entries[count-1].Revision-1, 10)
	}
	return history, nil
}

func svnText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "") + "…"
}

func svnRevision(value string) int64 {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != value {
		return 0
	}
	return n
}

func svnRelative(base, absolute string) (string, bool) {
	value := strings.TrimPrefix(absolute, "/")
	if base == "." && value != "" {
		return value, validSVNPath(value)
	}
	if value == base || base == "." && value == "" {
		return ".", true
	}
	value, ok := strings.CutPrefix(value, base+"/")
	return value, ok && validSVNPath(value)
}

func (w svnWorkingCopy) revisionPaths(ctx context.Context, scope, revision string) (string, []svnLogPath, error) {
	relative, err := w.scope(scope)
	if err != nil {
		return "", nil, err
	}
	number := svnRevision(revision)
	if number < 1 {
		return "", nil, sdk.GitInvalidPath
	}
	entries, err := w.log(ctx, relative, number, "--verbose", "-r", revision)
	if err != nil {
		return "", nil, err
	}
	if len(entries) != 1 || entries[0].Revision != number {
		return "", nil, sdk.GitMissing
	}
	return relative, entries[0].Paths, nil
}

func (w svnWorkingCopy) changedPaths(ctx context.Context, scope, revision string) (sdk.RepositoryStatus, error) {
	status := sdk.RepositoryStatus{Branch: w.location(), Head: revision, Changes: []sdk.Change{}}
	base, changes, err := w.revisionPaths(ctx, scope, revision)
	if err != nil {
		return status, err
	}
	size := 0
	for _, item := range changes {
		relative, ok := svnRelative(base, item.Path)
		if !ok {
			continue
		}
		if len(status.Changes) >= svnStatusLimit {
			status.Truncated = true
			break
		}
		name := "modified"
		switch item.Action {
		case "A":
			name = "added"
		case "D":
			name = "deleted"
		case "R":
			name = "replaced"
		}
		change := sdk.Change{Path: relative, Status: name, Removed: name == "deleted",
			SVN: &sdk.SvnChange{Properties: item.Properties == "true"}}
		if previous, ok := svnRelative(base, item.CopyPath); item.CopyPath != "" && ok && previous != relative {
			change.PreviousPath = previous
		}
		encoded, _ := json.Marshal(change)
		if size+len(encoded) > 88<<10 {
			status.Truncated = true
			break
		}
		size += len(encoded)
		status.Changes = append(status.Changes, change)
	}
	return status, nil
}

func svnJoin(base, relative string) string {
	return path.Join(base, relative)
}
