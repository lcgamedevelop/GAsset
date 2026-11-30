package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type SyncObservation struct {
	Path       string
	Kind       string
	Size       int64
	Digest     string
	Identity   string
	Stamp      string
	Problem    string
	DigestUsed bool
}

// SyncRules returns the revisions that affect comparison visibility.
func (s *Session) SyncRules(ctx context.Context) (string, error) {
	workspace, err := s.WorkspaceIgnores(ctx)
	global := DefaultGlobalIgnores()
	if s.globalIgnores != nil {
		global = s.globalIgnores()
	}
	return global.Revision + "/" + workspace.Revision, err
}

// WalkSyncFolder streams a mounted directory in bounded filesystem batches.
// The caller owns ordering, persistence, and the total entry budget.
func (target ImportTarget) WalkSyncFolder(ctx context.Context, permits func(string) bool,
	cached func(path, stamp string) (string, error), visit func(SyncObservation) error) error {
	mount, err := openPhysicalMount(target.root)
	if err != nil {
		return err
	}
	defer mount.Close()
	directory := filepath.ToSlash(target.directory)
	if err := verifyScanDirectory(mount, directory); err != nil {
		return err
	}
	if err := checkedIdentity(mount, target.directory, target.info, false); err != nil {
		return ErrSourceRevision
	}
	selected, err := mount.OpenRoot(target.directory)
	if err != nil {
		return err
	}
	defer selected.Close()
	if err := checkedIdentity(selected, ".", target.info, false); err != nil {
		return ErrSourceRevision
	}
	workspace, err := target.session.WorkspaceIgnores(ctx)
	if err != nil {
		return err
	}
	global := DefaultGlobalIgnores()
	if target.session.globalIgnores != nil {
		global = target.session.globalIgnores()
	}
	ignore := newIgnoreScan(mount, target.root.ID, global, workspace)
	if ignore.ignoredAncestor(directory) != "" {
		return errors.New("the selected comparison directory is ignored")
	}
	policy, _ := ActiveTransferPolicy(ctx)
	var appendDirectory func(*os.Root, string, string, int) error
	appendDirectory = func(parent *os.Root, name, relative string, depth int) error {
		if depth > transferTreeMaxDepth {
			return visit(SyncObservation{Path: relative, Kind: "directory", Problem: "depth_limit"})
		}
		before, err := parent.Lstat(name)
		if err != nil || !before.IsDir() {
			return errors.Join(ErrSourceRevision, err)
		}
		current, err := parent.OpenRoot(name)
		if err != nil {
			if relative == "" {
				return err
			}
			return visit(SyncObservation{Path: relative, Kind: "directory", Problem: "unreadable"})
		}
		defer current.Close()
		if err := checkedIdentity(current, ".", before, false); err != nil {
			return errors.Join(ErrSourceRevision, err)
		}
		folder, err := current.Open(".")
		if err != nil {
			return err
		}
		defer folder.Close()
		id, err := FileIdentity(folder)
		if err != nil {
			return err
		}
		if relative != "" {
			if err := visit(SyncObservation{Path: relative, Kind: "directory", Identity: id}); err != nil {
				return err
			}
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, readErr := folder.ReadDir(256)
			for _, entry := range entries {
				child := path.Join(relative, entry.Name())
				mounted := path.Join(directory, child)
				if strings.HasPrefix(entry.Name(), ".") || ignore.entryIgnored(mounted, entry.IsDir()) {
					continue
				}
				if !ValidTransferPath(child) {
					if err := visit(SyncObservation{Path: child, Problem: "unsupported_path"}); err != nil {
						return err
					}
					continue
				}
				if !permits(mounted) {
					continue
				}
				if entry.IsDir() {
					if err := appendDirectory(current, entry.Name(), child, depth+1); err != nil {
						return err
					}
					continue
				}
				row, err := observeSyncFile(ctx, current, entry.Name(), child, policy.FileMaxBytes, cached)
				if err != nil {
					return err
				}
				if err := visit(row); err != nil {
					return err
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				return readErr
			}
		}
		// Forget the rules for a completed branch. Its ancestors are still
		// in use and unrelated branches cannot inherit these entries.
		delete(ignore.git, path.Join(directory, relative))
		after, err := parent.Lstat(name)
		if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			return errors.Join(ErrSourceRevision, err)
		}
		return nil
	}
	if err := appendDirectory(selected, ".", "", 0); err != nil {
		return err
	}
	if err := checkedIdentity(mount, target.directory, target.info, false); err != nil {
		return ErrSourceRevision
	}
	return nil
}

func observeSyncFile(ctx context.Context, mount *os.Root, mounted, relative string, limit int64,
	cached func(path, stamp string) (string, error)) (SyncObservation, error) {
	row := SyncObservation{Path: relative, Kind: "file"}
	native := filepath.FromSlash(mounted)
	info, err := mount.Lstat(native)
	if err != nil || !info.Mode().IsRegular() {
		row.Problem = "unreadable_or_unsupported"
		return row, nil
	}
	row.Size = info.Size()
	if row.Size > limit {
		row.Problem = "file_limit"
		return row, nil
	}
	file, err := mount.Open(native)
	if err != nil {
		row.Problem = "unreadable_or_unsupported"
		return row, nil
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !sameSource(info, actual) {
		row.Problem = "stale_handle"
		return row, nil
	}
	row.Identity, err = FileIdentity(file)
	if err != nil {
		return row, err
	}
	if change := syncFileChangeStamp(info); change != "" {
		row.Stamp = fmt.Sprintf("%s/%d/%d/%s", row.Identity, row.Size, info.ModTime().UnixNano(), change)
		if cached != nil {
			row.Digest, err = cached(relative, row.Stamp)
			if err != nil {
				return row, err
			}
			row.DigestUsed = row.Digest != ""
		}
	}
	if row.Digest == "" {
		row.Digest, err = transferContentDigest(ctx, file, row.Size)
		if err != nil {
			if ctx.Err() != nil {
				return row, ctx.Err()
			}
			row.Problem = "unreadable_or_unsupported"
		}
	}
	after, err := mount.Lstat(native)
	if err != nil || !sameSource(info, after) || syncFileChangeStamp(info) != syncFileChangeStamp(after) {
		row.Problem = "stale_handle"
	}
	return row, nil
}

func (source ImportSource) StableIdentity() (string, error) {
	if source.info == nil {
		return "", ErrSourceRevision
	}
	parent, err := os.OpenRoot(source.parent.Path)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if err := checkedIdentity(parent, ".", source.parent.info, false); err != nil {
		return "", ErrSourceRevision
	}
	return recoveryIdentity(parent, source.Name(), source.info)
}
