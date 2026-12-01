package gitworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var svnCommittedRevision = regexp.MustCompile(`(?m)^Committed revision ([1-9][0-9]*)\.\r?$`)
var svnUpdatedRevision = regexp.MustCompile(`(?m)^(?:Updated to|Switched to|At) revision ([1-9][0-9]*)\.\r?$`)

func NormalizeSVNTargets(input []sdk.SvnTarget) ([]sdk.SvnTarget, error) {
	if len(input) < 1 || len(input) > svnMaxTargets {
		return nil, sdk.GitInvalidPath
	}
	var size int
	seen := make(map[string]bool, len(input))
	for _, target := range input {
		size += len(target.Path)
		if size > 20_000 || !validSVNPath(target.Path) {
			return nil, sdk.GitInvalidPath
		}
		if subtree, exists := seen[target.Path]; exists && subtree != target.Subtree {
			return nil, sdk.GitInvalidPath
		}
		seen[target.Path] = target.Subtree
	}
	out := make([]sdk.SvnTarget, 0, len(seen))
	for name, subtree := range seen {
		out = append(out, sdk.SvnTarget{Path: name, Subtree: subtree})
	}
	slices.SortFunc(out, func(a, b sdk.SvnTarget) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func (w svnWorkingCopy) targetInfo(ctx context.Context, relative string) (svnInfo, error) {
	if err := w.verifyPath(relative); err != nil {
		return svnInfo{}, err
	}
	info, err := svnInfoFor(ctx, w.dir, svnLocal(relative))
	if err != nil {
		return info, err
	}
	if !sameSVNPath(info.WCRoot, w.dir) || info.UUID != w.info.UUID ||
		!sameSVNURL(info.URL, svnURL(w.info.URL, relative)) {
		return info, sdk.GitPermission
	}
	return info, nil
}

func svnSubtree(info svnInfo, entry svnStatusEntry) bool {
	return info.Kind == "dir" && (entry.Status.Item == "deleted" || entry.Status.Copied)
}

func (w svnWorkingCopy) review(ctx context.Context, input []sdk.SvnTarget) (sdk.CommitReview, error) {
	review := sdk.CommitReview{Branch: w.location(), Destination: publicSVNURL(w.info.URL), Files: []sdk.Change{}}
	targets, err := NormalizeSVNTargets(input)
	if err != nil {
		return review, err
	}
	status, err := w.status(ctx)
	if err != nil {
		return review, err
	}
	if status.view.SVN.StatusRevision == "" {
		return review, svnResourceLimit
	}
	selected := make(map[string]bool, len(targets))
	for _, target := range targets {
		selected[target.Path] = true
	}
	proof := []string{w.identity, w.info.URL, w.info.UUID}
	byteBudget := int64(2) << 30
	for _, target := range targets {
		entry, ok := status.byPath[target.Path]
		change, visible := status.change(entry)
		if !ok || !visible || !change.SVN.Selectable {
			return review, fmt.Errorf("svn_target_ineligible: %s", target.Path)
		}
		info, err := w.targetInfo(ctx, target.Path)
		if err != nil {
			return review, err
		}
		change.SVN.Subtree = svnSubtree(info, entry)
		if change.SVN.Subtree != target.Subtree {
			return review, fmt.Errorf("svn_subtree_review_required: %s", target.Path)
		}
		if err := status.dependencies(target.Path, selected); err != nil {
			return review, err
		}
		if info.CopyFromURL != "" {
			if svnRevision(info.CopyFromRev) == 0 || !svnRepositoryContains(w.info.RootURL, info.CopyFromURL) {
				return review, sdk.GitPermission
			}
			change.SVN.CopySource, change.SVN.CopyRevision = publicSVNURL(info.CopyFromURL), info.CopyFromRev
		} else if target.Subtree && entry.Status.Copied {
			return review, sdk.GitPermission
		}
		meta, _ := json.Marshal(entry)
		var properties []byte
		if !change.Removed {
			data, err := w.properties(ctx, svnLocal(target.Path))
			if err != nil {
				return review, err
			}
			values, err := svnPropertyValues(data)
			if err != nil {
				return review, err
			}
			properties, err = json.Marshal(values)
			if err != nil {
				return review, err
			}
		}
		body := ""
		if info.Kind == "file" && !change.Removed {
			body, err = w.fileProof(ctx, target.Path, &byteBudget)
			if err != nil {
				return review, err
			}
		}
		proof = append(proof, string(meta), info.URL, info.Schedule, info.Revision, info.CopyFromURL, info.CopyFromRev,
			string(properties), body)
		if target.Subtree {
			subtree, pending, err := w.subtreeProof(status, target.Path, selected)
			if err != nil {
				return review, err
			}
			proof = append(proof, subtree)
			if entry.Status.Copied {
				change.SVN.PendingEdits = pending
			}
		}
		review.Files = append(review.Files, change)
	}
	review.Revision, review.CanCommit = svnDigest(proof...), true
	return review, ctx.Err()
}

func svnRepositoryContains(root, target string) bool {
	base, rootErr := url.Parse(root)
	child, childErr := url.Parse(target)
	if rootErr != nil || childErr != nil || hasSVNPassword(base) || hasSVNPassword(child) ||
		child.RawQuery != "" || child.Fragment != "" || base.Scheme != child.Scheme || base.Host != child.Host ||
		base.User.Username() != child.User.Username() {
		return false
	}
	relative, ok := strings.CutPrefix(child.Path, strings.TrimRight(base.Path, "/")+"/")
	return base.Path == child.Path || ok && validSVNPath(relative)
}

func (s svnWorkingStatus) dependencies(relative string, selected map[string]bool) error {
	entry := s.byPath[relative]
	for _, other := range []string{entry.Status.MovedFrom, entry.Status.MovedTo} {
		other = filepath.ToSlash(other)
		if other != "" && !selected[other] {
			return fmt.Errorf("svn_move_pair_required: %s", other)
		}
	}
	if relative != "." {
		for parent := path.Dir(relative); ; parent = path.Dir(parent) {
			switch s.byPath[parent].Status.Item {
			case "added", "replaced", "deleted":
				if !selected[parent] {
					return fmt.Errorf("svn_parent_required: %s", parent)
				}
			}
			if parent == "." {
				break
			}
		}
	}
	return nil
}

func (w svnWorkingCopy) subtreeProof(state svnWorkingStatus, relative string, selected map[string]bool) (string, int, error) {
	var proof []string
	var pending int
	for _, entry := range state.entries {
		if relative != "." && !strings.HasPrefix(entry.Path, relative+"/") || entry.Path == relative {
			continue
		}
		if state.boundary(entry.Path) != "" || entry.Status.TreeConflict || entry.Status.Props == "conflicted" ||
			entry.Status.Item == "conflicted" || entry.Status.Item == "obstructed" || entry.Status.Item == "incomplete" {
			return "", 0, sdk.GitPermission
		}
		if err := w.verifyPath(entry.Path); err != nil {
			return "", 0, err
		}
		body, _ := json.Marshal(entry)
		proof = append(proof, string(body))
		if svnModified(entry) && !selected[entry.Path] {
			pending++
		}
	}
	slices.Sort(proof)
	return svnDigest(proof...), pending, nil
}

func (w svnWorkingCopy) fileProof(ctx context.Context, relative string, remaining *int64) (string, error) {
	root, err := os.OpenRoot(w.dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := filepath.FromSlash(relative)
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Readlink(name)
		return svnDigest("link", target), err
	}
	if !info.Mode().IsRegular() || info.Size() > *remaining {
		return "", svnResourceLimit
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return "", sdk.GitVersionConflict
	}
	h := sha256.New()
	var copied int64
	buffer := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		copied += int64(n)
		if copied > *remaining {
			return "", svnResourceLimit
		}
		_, _ = h.Write(buffer[:n])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(current, info) || current.Size() != info.Size() ||
		!current.ModTime().Equal(info.ModTime()) || copied != info.Size() {
		return "", sdk.GitVersionConflict
	}
	*remaining -= copied
	return hex.EncodeToString(h.Sum(nil)), nil
}

func svnPrepareCommit(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReview, error) {
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, sdk.CommitReview{}, err
	}
	review, err := w.review(ctx, in.SVN.Targets)
	if review.SVNProblem = svnPathIssue(err); review.SVNProblem != nil {
		err = nil
	}
	return nil, review, err
}

func svnPathIssue(err error) *sdk.SvnPathIssue {
	if err == nil {
		return nil
	}
	code, path, ok := strings.Cut(err.Error(), ": ")
	if !ok || !validSVNPath(path) {
		return nil
	}
	switch code {
	case "svn_target_ineligible", "svn_subtree_review_required", "svn_move_pair_required", "svn_parent_required":
		return &sdk.SvnPathIssue{Code: code, Path: path}
	}
	return nil
}

func svnCommit(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	var receipt sdk.CommitReceipt
	if !utf8.ValidString(in.Message) || len(in.Message) > 8192 || strings.TrimSpace(in.Message) == "" ||
		strings.ContainsRune(in.Message, 0) || in.Revision == "" {
		return nil, receipt, sdk.GitInvalidPath
	}
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, receipt, err
	}
	review, err := w.review(ctx, in.SVN.Targets)
	if err != nil || review.Revision != in.Revision {
		return nil, receipt, sdk.GitVersionConflict
	}
	message := append([]byte(nil), in.Message...)
	file, err := os.CreateTemp("", "gasset-svn-message-*")
	if err != nil {
		return nil, receipt, err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(message)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return nil, receipt, err
	}
	args := []string{"commit", "--depth", "empty", "--no-unlock", "--force-log",
		"--encoding", "UTF-8", "--file", file.Name(), "--"}
	for _, change := range review.Files {
		args = append(args, svnLocal(change.Path))
	}
	body, runErr := svnCommand(ctx, w.dir, svnTextBytes, args...)
	receipt.Revision = svnOutputRevision(svnCommittedRevision, body)
	if receipt.Revision == "" {
		if errors.Is(runErr, svnOutOfDate) || errors.Is(runErr, sdk.GitPathTooLong) ||
			errors.Is(runErr, sdk.SvnClientUnavailable) {
			return nil, receipt, runErr
		}
		receipt.Effects = "unknown"
		receipt.Diagnostic = "operation_interrupted"
		if runErr != nil {
			receipt.Diagnostic = runErr.Error()
		}
		return nil, receipt, nil
	}
	receipt.Effects = "committed"
	if runErr != nil {
		receipt.Diagnostic = runErr.Error()
	}
	w.afterWrite(ctx, &receipt)
	return nil, receipt, nil
}

func svnOutputRevision(pattern *regexp.Regexp, body []byte) string {
	match := pattern.FindSubmatch(body)
	if len(match) == 2 {
		return string(match[1])
	}
	return ""
}

func svnAdd(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	return svnChangeWorkingCopy(ctx, in, "add")
}

func svnUpdate(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	return svnChangeWorkingCopy(ctx, in, "update")
}

func svnSwitch(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	return svnChangeWorkingCopy(ctx, in, "switch")
}

func svnChangeWorkingCopy(ctx context.Context, in sdk.RepositoryRequest, action string) (*mcp.CallToolResult, sdk.CommitReceipt, error) {
	var receipt sdk.CommitReceipt
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, receipt, err
	}
	status, err := w.status(ctx)
	if err != nil {
		return nil, receipt, err
	}
	if in.Revision == "" || in.Revision != status.view.SVN.StatusRevision {
		return nil, receipt, sdk.GitVersionConflict
	}
	var args []string
	if action == "add" {
		args, err = w.addArguments(ctx, status, in.SVN.Targets)
	} else {
		args, err = w.locationArguments(ctx, status, action, in.SVN.Scope)
	}
	if err != nil {
		if issue := svnPathIssue(err); issue != nil {
			return nil, sdk.CommitReceipt{Effects: "failed", Diagnostic: issue.Code, SVNProblem: issue}, nil
		}
		return nil, receipt, err
	}
	body, runErr := svnCommand(ctx, w.dir, svnTextBytes, args...)
	receipt.Effects = "completed"
	receipt.Revision = svnOutputRevision(svnUpdatedRevision, body)
	if runErr != nil {
		receipt.Effects = "unknown"
		receipt.Diagnostic = runErr.Error()
	}
	w.afterWrite(ctx, &receipt)
	return nil, receipt, nil
}

func (w svnWorkingCopy) addArguments(ctx context.Context, status svnWorkingStatus, selection []sdk.SvnTarget) ([]string, error) {
	targets, err := NormalizeSVNTargets(selection)
	if err != nil || len(targets) != 1 || targets[0].Subtree {
		return nil, sdk.GitInvalidPath
	}
	target := targets[0].Path
	if err := w.verifyPath(target); err != nil {
		return nil, err
	}
	entry, ok := status.byPath[target]
	if !ok {
		for ancestor := path.Dir(target); ancestor != "."; ancestor = path.Dir(ancestor) {
			if status.byPath[ancestor].Status.Item == "unversioned" {
				return nil, fmt.Errorf("svn_parent_required: %s", ancestor)
			}
		}
	}
	if !ok || entry.Status.Item != "unversioned" || status.boundary(target) != "" {
		return nil, sdk.GitInvalidPath
	}
	parent, err := w.targetInfo(ctx, path.Dir(target))
	if err != nil || parent.Kind != "dir" {
		return nil, fmt.Errorf("svn_parent_required: %s", path.Dir(target))
	}
	return []string{"add", "--depth", "empty", "--", svnLocal(target)}, nil
}

func (w svnWorkingCopy) locationArguments(ctx context.Context, status svnWorkingStatus, action, scope string) ([]string, error) {
	for _, entry := range status.entries {
		if status.boundary(entry.Path) == "svn_external" || entry.Status.Item == "unversioned" || entry.Status.Item == "ignored" {
			continue
		}
		if err := w.verifyPath(entry.Path); err != nil {
			return nil, err
		}
		if entry.Status.Switched {
			info, err := svnInfoFor(ctx, w.dir, svnLocal(entry.Path))
			if err != nil || !sameSVNPath(info.WCRoot, w.dir) || info.UUID != w.info.UUID ||
				!sameSVNURL(info.RootURL, w.info.RootURL) || !svnRepositoryContains(w.info.RootURL, info.URL) {
				return nil, sdk.GitPermission
			}
		}
	}
	args := []string{action, "--ignore-externals", "--accept", "postpone", "--"}
	if action == "switch" {
		if !status.view.SVN.CanSwitch || scope == "" || scope == "current" {
			return nil, sdk.GitVersionConflict
		}
		relative, err := w.scope(scope)
		if err != nil || relative == w.repositoryPath() {
			return nil, sdk.GitInvalidPath
		}
		info, err := w.scopeInfo(ctx, relative)
		if err != nil {
			return nil, err
		}
		args = append(args, svnURL(w.info.RootURL, relative)+"@"+info.Revision)
	}
	return append(args, "."), nil
}

func (w svnWorkingCopy) afterWrite(ctx context.Context, receipt *sdk.CommitReceipt) {
	info, err := svnInfoFor(ctx, w.dir, svnLocal("."))
	if err == nil {
		w.info = info
		status, err := w.status(ctx)
		if err == nil && status.view.SVN.StatusRevision != "" {
			receipt.Conflicts = status.conflicts()
			if len(receipt.Conflicts) > svnMaxTargets {
				receipt.Conflicts = receipt.Conflicts[:svnMaxTargets]
				receipt.StatusProblem = string(svnResourceLimit)
			}
			return
		}
	}
	receipt.StatusProblem = "svn_status_unavailable"
}
