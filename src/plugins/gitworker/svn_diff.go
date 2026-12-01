package gitworker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type svnSnapshot struct {
	path    string
	version sdk.GitSnapshotVersion
	present bool
	props   bool
}

func (w svnWorkingCopy) snapshots(ctx context.Context, in sdk.RepositoryRequest) ([2]svnSnapshot, error) {
	if !validSVNPath(in.File) {
		return [2]svnSnapshot{}, sdk.GitInvalidPath
	}
	if in.Revision != "" {
		return w.revisionSnapshots(ctx, in)
	}
	if err := w.verifyPath(in.File); err != nil {
		return [2]svnSnapshot{}, err
	}
	state, err := w.status(ctx)
	if err != nil || state.view.SVN.StatusRevision == "" {
		return [2]svnSnapshot{}, errors.Join(err, svnResourceLimit)
	}
	if state.boundary(in.File) != "" {
		return [2]svnSnapshot{}, sdk.GitPermission
	}
	row, ok := state.byPath[in.File]
	if !ok {
		return [2]svnSnapshot{}, sdk.GitMissing
	}
	status := row.Status.Item
	before := svnSnapshot{path: in.File, version: sdk.GitSnapshotVersion{Kind: "svn_base"},
		present: status != "unversioned" && status != "added" && status != "none"}
	if status == "replaced" && row.Status.Revision > 0 {
		before.version = sdk.GitSnapshotVersion{Kind: "svn_base",
			Scope: w.repositoryPath(), Revision: strconv.FormatInt(row.Status.Revision, 10)}
	}
	before.props = before.present
	after := svnSnapshot{path: in.File, version: sdk.GitSnapshotVersion{Kind: "worktree"},
		present: status != "deleted" && status != "missing"}
	after.props = after.present && status != "unversioned"
	return [2]svnSnapshot{before, after}, nil
}

func (w svnWorkingCopy) revisionSnapshots(ctx context.Context, in sdk.RepositoryRequest) ([2]svnSnapshot, error) {
	var pair [2]svnSnapshot
	base, paths, err := w.revisionPaths(ctx, in.SVN.Scope, in.Revision)
	if err != nil {
		return pair, err
	}
	for _, item := range paths {
		relative, ok := svnRelative(base, item.Path)
		if !ok || relative != in.File {
			continue
		}
		n := svnRevision(in.Revision)
		before, after := svnSnapshot{path: in.File, present: item.Action != "A" && n > 1},
			svnSnapshot{path: in.File, present: item.Action != "D"}
		before.version = sdk.GitSnapshotVersion{Kind: "svn_revision", Scope: base, Revision: strconv.FormatInt(n-1, 10)}
		after.version = sdk.GitSnapshotVersion{Kind: "svn_revision", Scope: base, Revision: in.Revision}
		if previous, ok := svnRelative(base, item.CopyPath); item.CopyPath != "" && ok && item.CopyRev > 0 {
			before.path, before.version.Revision, before.present = previous, strconv.FormatInt(item.CopyRev, 10), true
		}
		before.props, after.props = before.present, after.present
		return [2]svnSnapshot{before, after}, nil
	}
	return pair, sdk.GitMissing
}

func (w svnWorkingCopy) snapshotTarget(ctx context.Context, version sdk.GitSnapshotVersion, path string) (string, string, error) {
	if !validSVNPath(path) {
		return "", "", sdk.GitInvalidPath
	}
	switch version.Kind {
	case "worktree":
		if err := w.verifyPath(path); err != nil {
			return "", "", err
		}
		return svnLocal(path), "", nil
	case "svn_base":
		if version.Revision != "" {
			if version.Scope != w.repositoryPath() || svnRevision(version.Revision) == 0 {
				return "", "", sdk.GitInvalidPath
			}
			return svnURL(w.info.URL, path) + "@" + version.Revision, version.Revision, nil
		}
		if _, err := w.targetInfo(ctx, path); err != nil {
			return "", "", err
		}
		return svnLocal(path), "BASE", nil
	case "svn_revision":
		if _, err := w.scope(w.scopeID(version.Scope)); err != nil || svnRevision(version.Revision) == 0 {
			return "", "", sdk.GitInvalidPath
		}
		return svnURL(w.info.RootURL, svnJoin(version.Scope, path)) + "@" + version.Revision, version.Revision, nil
	default:
		return "", "", sdk.GitInvalidPath
	}
}

func (w svnWorkingCopy) readSnapshot(ctx context.Context, version sdk.GitSnapshotVersion, path string, limit int) ([]byte, error) {
	target, revision, err := w.snapshotTarget(ctx, version, path)
	if err != nil {
		return nil, err
	}
	if version.Kind == "worktree" {
		mount := library.Root{Path: w.dir}
		root, err := mount.OpenPhysical()
		if err != nil {
			return nil, err
		}
		info, err := root.Lstat(filepath.FromSlash(path))
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			link, readErr := root.Readlink(filepath.FromSlash(path))
			root.Close()
			return []byte("link " + link), readErr
		}
		root.Close()
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.IsDir() {
			return nil, sdk.GitMissing
		}
		if err != nil {
			return nil, err
		}
		if info.Size() > int64(limit) {
			return nil, svnResourceLimit
		}
		return mount.ReadBounded(ctx, path, limit)
	}
	// The same peg and operative revision prevent an old path from resolving
	// to a later node that reused its name.
	info, err := svnInfoFor(ctx, w.dir, target)
	if err != nil {
		return nil, err
	}
	if info.Kind != "file" || version.Kind == "svn_base" && svnRevision(info.Revision) < 1 {
		return nil, sdk.GitMissing
	}
	return svnCommand(ctx, w.dir, limit, "cat", "-r", revision, "--", target)
}

func (w svnWorkingCopy) properties(ctx context.Context, target string, revisions ...string) ([]byte, error) {
	args := []string{"proplist", "--xml", "--verbose", "--depth", "empty"}
	if len(revisions) > 0 && revisions[0] != "" {
		args = append(args, "-r", revisions[0])
	}
	return svnCommand(ctx, w.dir, 128<<10, append(args, "--", target)...)
}

func (w svnWorkingCopy) snapshotProperties(ctx context.Context, side svnSnapshot) (map[string]string, error) {
	values := make(map[string]string)
	if !side.props {
		return values, nil
	}
	target, revision, err := w.snapshotTarget(ctx, side.version, side.path)
	if err != nil {
		return values, err
	}
	body, err := w.properties(ctx, target, revision)
	if err != nil {
		return values, err
	}
	return svnPropertyValues(body)
}

func svnPropertyValues(body []byte) (map[string]string, error) {
	values := make(map[string]string)
	var result struct {
		Properties []struct {
			Name     string `xml:"name,attr"`
			Encoding string `xml:"encoding,attr"`
			Value    string `xml:",chardata"`
		} `xml:"target>property"`
	}
	if xml.Unmarshal(body, &result) != nil {
		return values, svnCommandFailed
	}
	for _, property := range result.Properties {
		value := property.Value
		if property.Encoding != "" {
			value = "[" + property.Encoding + "] " + value
		}
		values[property.Name] = value
	}
	return values, nil
}

func (w svnWorkingCopy) propertyDifference(ctx context.Context, sides [2]svnSnapshot) (string, error) {
	before, err := w.snapshotProperties(ctx, sides[0])
	if err != nil {
		return "", err
	}
	after, err := w.snapshotProperties(ctx, sides[1])
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(before)+len(after))
	for name := range before {
		names = append(names, name)
	}
	for name := range after {
		if _, exists := before[name]; !exists {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var text strings.Builder
	for _, name := range names {
		old, had := before[name]
		current, has := after[name]
		if had == has && old == current {
			continue
		}
		_, _ = text.WriteString(name + "\n")
		if had {
			_, _ = text.WriteString("- " + strings.ReplaceAll(svnText(old, 2048), "\n", "\n- ") + "\n")
		}
		if has {
			_, _ = text.WriteString("+ " + strings.ReplaceAll(svnText(current, 2048), "\n", "\n+ ") + "\n")
		}
		if text.Len() >= 6000 {
			return svnText(text.String(), 6000), nil
		}
	}
	return text.String(), nil
}

func svnDiff(ctx context.Context, _ *mcp.CallToolRequest, in sdk.RepositoryRequest) (*mcp.CallToolResult, sdk.Difference, error) {
	var difference sdk.Difference
	w, err := openSVN(ctx, in, false)
	if err != nil {
		return nil, difference, err
	}
	sides, err := w.snapshots(ctx, in)
	if err != nil {
		return nil, difference, err
	}
	results := []*string{&difference.Before, &difference.After}
	for i, side := range sides {
		if !side.present {
			continue
		}
		body, err := w.readSnapshot(ctx, side.version, side.path, 32<<10)
		switch {
		case errors.Is(err, sdk.GitMissing):
		case errors.Is(err, svnResourceLimit):
			difference.Binary = true
		case err != nil:
			return nil, difference, err
		case !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0:
			difference.Binary = true
		default:
			*results[i] = string(body)
		}
	}
	if difference.Binary {
		difference.Before, difference.After = "", ""
	}
	difference.Properties, err = w.propertyDifference(ctx, sides)
	if data, _ := json.Marshal(difference); len(data) >= 96<<10 {
		return nil, sdk.Difference{}, svnResourceLimit
	}
	return nil, difference, err
}

func svnCaptureComparison(ctx context.Context, _ *mcp.CallToolRequest, in sdk.GitCaptureRequest) (*mcp.CallToolResult, sdk.GitComparisonPair, error) {
	var pair sdk.GitComparisonPair
	w, err := openSVN(ctx, in.RepositoryRequest, false)
	if err != nil {
		return nil, pair, err
	}
	if !filepath.IsAbs(in.Scratch) {
		return nil, pair, sdk.GitInvalidPath
	}
	sides, err := w.snapshots(ctx, in.RepositoryRequest)
	if err != nil {
		return nil, pair, err
	}
	for i, destination := range []*sdk.GitSnapshotSide{&pair.Before, &pair.After} {
		side := sides[i]
		destination.Path, destination.Version, destination.State = side.path, side.version, "missing"
		destination.Revision = side.version.Revision
		if !side.present {
			continue
		}
		body, err := w.readSnapshot(ctx, side.version, side.path, sdk.GitSnapshotBytes)
		if errors.Is(err, sdk.GitMissing) {
			continue
		}
		if err == nil {
			err = writeComparisonBlob(filepath.Join(in.Scratch, []string{"before", "after"}[i]), body)
		}
		if err != nil {
			destination.State, destination.Problem = "unavailable", err.Error()
			continue
		}
		digest := sha256.Sum256(body)
		destination.Object, destination.Size, destination.State = hex.EncodeToString(digest[:]), int64(len(body)), "present"
	}
	pair.Properties, err = w.propertyDifference(ctx, sides)
	return nil, pair, err
}

func svnReadComparisonAsset(ctx context.Context, _ *mcp.CallToolRequest, in sdk.GitComparisonAssetRequest) (*mcp.CallToolResult, sdk.GitComparisonAsset, error) {
	var asset sdk.GitComparisonAsset
	w, err := openSVN(ctx, sdk.RepositoryRequest{Root: in.Root, Identity: in.Identity, SVN: in.SVN}, false)
	if err != nil {
		return nil, asset, err
	}
	if in.Limit < 1 || in.Limit > sdk.GitSnapshotBytes || in.Destination != "" && !filepath.IsAbs(in.Destination) {
		return nil, asset, sdk.GitInvalidPath
	}
	if in.Version.Kind == "worktree" || in.Version.Kind == "svn_base" {
		state, err := w.status(ctx)
		if err != nil || state.view.SVN.StatusRevision == "" || state.boundary(in.Path) != "" {
			return nil, asset, sdk.GitPermission
		}
	}
	body, err := w.readSnapshot(ctx, in.Version, in.Path, in.Limit)
	if err != nil {
		return nil, asset, err
	}
	digest := sha256.Sum256(body)
	asset = sdk.GitComparisonAsset{Object: hex.EncodeToString(digest[:]), Size: int64(len(body))}
	if in.ExpectedObject != "" && in.ExpectedObject != asset.Object {
		return nil, asset, sdk.GitVersionConflict
	}
	if in.Destination != "" {
		err = writeComparisonBlob(in.Destination, body)
	}
	return nil, asset, err
}
