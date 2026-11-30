package gitworker

import (
	"context"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func commitTreeChanges(ctx context.Context, before, after *object.Tree) (object.Changes, error) {
	if before == nil {
		before = &object.Tree{}
	}
	options := *object.DefaultDiffTreeOptions
	options.RenameLimit = 200
	return object.DiffTreeWithOptions(ctx, before, after, &options)
}

func commitPathChanges(ctx context.Context, commit *object.Commit) ([]sdk.Change, error) {
	after, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	var before *object.Tree
	if commit.NumParents() > 0 {
		parent, err := commit.Parent(0)
		if err != nil {
			return nil, err
		}
		before, err = parent.Tree()
		if err != nil {
			return nil, err
		}
	}
	changes, err := commitTreeChanges(ctx, before, after)
	if err != nil {
		return nil, err
	}
	result := make([]sdk.Change, 0, len(changes))
	for _, change := range changes {
		old, next := change.From.Name, change.To.Name
		row := sdk.Change{Path: next, Status: "Modified"}
		switch {
		case old == "":
			row.Status = "Added"
		case next == "":
			row.Path, row.Status, row.Removed = old, "Deleted", true
		case old != next:
			row.PreviousPath, row.Status = old, "Renamed"
		case change.From.TreeEntry.Mode&0o170000 != change.To.TreeEntry.Mode&0o170000:
			row.Status = "Type_changed"
		}
		result = append(result, row)
	}
	return result, nil
}

func previousCommitPath(ctx context.Context, before, after *object.Tree, path string) (string, error) {
	if before == nil || after == nil {
		return path, nil
	}
	// If the destination already existed, this is an ordinary modification.
	if entry, err := before.FindEntry(path); err == nil && entry.Mode != filemode.Dir {
		return path, nil
	}
	changes, err := commitTreeChanges(ctx, before, after)
	if err != nil {
		return "", err
	}
	for _, change := range changes {
		if change.To.Name == path && change.From.Name != "" && change.From.Name != path {
			return change.From.Name, nil
		}
	}
	return path, nil
}
