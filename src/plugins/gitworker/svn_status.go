package gitworker

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type svnStatusEntry struct {
	Path   string `xml:"path,attr"`
	Status struct {
		Item         string `xml:"item,attr"`
		Props        string `xml:"props,attr"`
		Revision     int64  `xml:"revision,attr"`
		Copied       bool   `xml:"copied,attr"`
		Switched     bool   `xml:"switched,attr"`
		FileExternal bool   `xml:"file-external,attr"`
		TreeConflict bool   `xml:"tree-conflicted,attr"`
		MovedFrom    string `xml:"moved-from,attr"`
		MovedTo      string `xml:"moved-to,attr"`
	} `xml:"wc-status"`
}

type svnWorkingStatus struct {
	entries []svnStatusEntry
	byPath  map[string]svnStatusEntry
	blocked map[string]string
	view    sdk.RepositoryStatus
}

func svnStatus(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.RepositoryStatus, error) {
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, sdk.RepositoryStatus{}, err
	}
	if in.Revision != "" {
		value, err := w.changedPaths(ctx, in.SVN.Scope, in.Revision)
		return nil, value, err
	}
	state, err := w.status(ctx)
	return nil, state.view, err
}

func (w svnWorkingCopy) status(ctx context.Context) (svnWorkingStatus, error) {
	state := svnWorkingStatus{
		byPath: make(map[string]svnStatusEntry), blocked: make(map[string]string),
		view: sdk.RepositoryStatus{Branch: w.location(), Changes: []sdk.Change{}},
	}
	body, err := svnCommand(ctx, w.dir, svnXMLBytes, "status", "--xml", "--verbose", "--ignore-externals", "--", svnLocal("."))
	if errors.Is(err, svnResourceLimit) {
		state.view.Truncated = true
		state.view.SVN = &sdk.SvnLocation{Location: w.location(), RevisionState: "incomplete"}
		return state, nil
	}
	if err != nil {
		return state, err
	}
	var result struct {
		Entries []svnStatusEntry `xml:"target>entry"`
	}
	if err := xml.Unmarshal(body, &result); err != nil {
		return state, svnCommandFailed
	}
	state.entries = result.Entries
	directories := make(map[string]bool, len(state.entries))
	for i := range state.entries {
		entry := &state.entries[i]
		entry.Path = filepath.ToSlash(entry.Path)
		state.byPath[entry.Path] = *entry
		if entry.Path != "." {
			directories[path.Dir(entry.Path)] = true
		}
		switch {
		case entry.Status.FileExternal || entry.Status.Item == "external":
			state.blocked[entry.Path] = "svn_external"
		case entry.Status.Switched:
			state.blocked[entry.Path] = "svn_switched"
		}
	}
	slices.SortFunc(state.entries, func(a, b svnStatusEntry) int { return strings.Compare(a.Path, b.Path) })
	observed, err := json.Marshal(state.entries)
	if err != nil {
		return state, err
	}
	current := svnRevision(w.info.Revision)
	location := &sdk.SvnLocation{Location: w.location(), WorkingRevision: strconv.FormatInt(current, 10),
		RevisionState: "uniform", CanSwitch: true, StatusRevision: svnDigest(w.identity, w.info.URL, w.info.Revision, string(observed))}
	bytes, kindChecks := 0, 0
	for _, entry := range state.entries {
		s := entry.Status
		if s.Revision > 0 && s.Revision != current && state.boundary(entry.Path) == "" {
			location.RevisionState, location.WorkingRevision = "mixed", ""
		}
		if s.Switched || state.boundary(entry.Path) == "" && svnModified(entry) {
			location.CanSwitch = false
		}
		if !validSVNPath(entry.Path) {
			state.view.Truncated = true
			continue
		}
		if change, visible := state.change(entry); visible {
			if len(state.view.Changes) >= svnStatusLimit {
				state.view.Truncated = true
				continue
			}
			if change.SVN.Selectable && (s.Item == "deleted" || s.Item == "replaced" || s.Copied) {
				change.SVN.Subtree = directories[entry.Path]
				if !change.SVN.Subtree {
					kindChecks++
					if kindChecks <= 48 {
						info, err := w.targetInfo(ctx, entry.Path)
						if err == nil {
							change.SVN.Subtree = info.Kind == "dir"
						} else {
							change.SVN.Selectable, change.SVN.Problem = false, err.Error()
						}
					} else {
						change.SVN.Selectable, change.SVN.Problem = false, string(svnResourceLimit)
					}
				}
			}
			encoded, _ := json.Marshal(change)
			if bytes+len(encoded) > 88<<10 {
				state.view.Truncated = true
				continue
			}
			bytes += len(encoded)
			state.view.Changes = append(state.view.Changes, change)
		}
	}
	state.view.SVN = location
	state.view.Head = location.WorkingRevision
	return state, ctx.Err()
}

func svnModified(entry svnStatusEntry) bool {
	s := entry.Status
	return s.TreeConflict || s.Props == "modified" || s.Props == "conflicted" ||
		s.Item != "normal" && s.Item != "none" && s.Item != "unversioned" && s.Item != "ignored"
}

func (w svnWorkingCopy) location() string {
	relative := strings.TrimPrefix(w.info.Relative, "^/")
	if relative == "" {
		return "/"
	}
	return unescapeSVNLocation(relative)
}

func (s svnWorkingStatus) boundary(path string) string {
	if len(s.blocked) == 0 {
		return ""
	}
	for {
		if problem := s.blocked[path]; problem != "" {
			return problem
		}
		if path == "." {
			return ""
		}
		at := strings.LastIndexByte(path, '/')
		if at < 0 {
			path = "."
		} else {
			path = path[:at]
		}
	}
}

func (s svnWorkingStatus) change(entry svnStatusEntry) (sdk.Change, bool) {
	status := entry.Status
	detail := &sdk.SvnChange{Properties: status.Props == "modified" || status.Props == "conflicted"}
	change := sdk.Change{Path: entry.Path, Status: status.Item, SVN: detail}
	problem := s.boundary(entry.Path)
	conflict := status.TreeConflict || status.Item == "conflicted" || status.Props == "conflicted"
	switch {
	case conflict:
		change.Status = "conflicted"
		detail.Problem = "svn_conflict"
	case status.Item == "unversioned":
		detail.Addable = problem == ""
	case status.Item == "replaced":
		detail.Problem = "svn_replacement"
	case status.Item == "added", status.Item == "deleted", status.Item == "modified":
		detail.Selectable = problem == ""
		change.Removed = status.Item == "deleted"
	case status.Item == "missing", status.Item == "obstructed", status.Item == "incomplete":
		detail.Problem = "svn_" + status.Item
	case detail.Properties:
		change.Status = "properties"
		detail.Selectable = problem == ""
	default:
		return sdk.Change{}, false
	}
	if problem != "" {
		detail.Problem = problem
	}
	return change, true
}

func (s svnWorkingStatus) conflicts() []string {
	conflicts := []string{}
	for _, entry := range s.entries {
		if s.boundary(entry.Path) == "" &&
			(entry.Status.TreeConflict || entry.Status.Item == "conflicted" || entry.Status.Props == "conflicted") {
			conflicts = append(conflicts, entry.Path)
		}
	}
	slices.Sort(conflicts)
	return conflicts
}
