package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// MountedFolder is a directory inside a session's registered roots.
type MountedFolder struct {
	RootID   string `json:"rootId"`
	Relative string `json:"relative"`
	Path     string `json:"path"`
}

// IndexedFile resolves a native picker result inside the current mounts.
func (s *Session) IndexedFile(ctx context.Context, nativePath string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if !filepath.IsAbs(nativePath) {
		return Entry{}, errors.New("select an absolute workspace file path")
	}
	resolved, err := filepath.EvalSymlinks(nativePath)
	if err != nil {
		return Entry{}, err
	}
	root, relative, found := mountedPath(s.Workspace.Roots, "", resolved)
	if !found || relative == "." {
		return Entry{}, errors.New("file is outside the workspace")
	}
	return s.Catalog.findEntry(ctx, "e.root = ? AND e.path = ? AND e.directory = 0", root.ID, relative)
}

// ResolveFolder validates a mounted directory before a view changes location.
// Relative input is resolved inside the specified root.
func (s *Session) ResolveFolder(ctx context.Context, rootID, input string) (MountedFolder, error) {
	return s.resolveFolder(ctx, rootID, input, true)
}

// ResolveBrowseFolder includes the visibility policy when selecting a Files pane directory.
func (s *Session) ResolveBrowseFolder(ctx context.Context, rootID, input string, showHidden bool) (MountedFolder, error) {
	return s.resolveFolder(ctx, rootID, input, showHidden)
}

func (s *Session) resolveFolder(ctx context.Context, rootID, input string, showHidden bool) (MountedFolder, error) {
	if err := ctx.Err(); err != nil {
		return MountedFolder{}, err
	}
	if input == "" {
		return MountedFolder{}, errors.New("enter a folder path")
	}
	root, relative, found := mountedPath(s.Workspace.Roots, rootID, input)
	if !found {
		return MountedFolder{}, errors.New("path is outside the workspace")
	}
	mount, err := os.OpenRoot(root.Path)
	if err != nil {
		return MountedFolder{}, err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, relative); err != nil {
		return MountedFolder{}, err
	}
	if !showHidden && relative != "." {
		for component := range strings.SplitSeq(relative, "/") {
			if strings.HasPrefix(component, ".") {
				return MountedFolder{}, ErrBrowseHiddenFolder
			}
		}
		global, workspace, err := s.browseRules(ctx)
		if err != nil {
			return MountedFolder{}, err
		}
		if newIgnoreScan(mount, root.ID, global, workspace).ignoredAncestor(relative) != "" {
			return MountedFolder{}, ErrBrowseHiddenFolder
		}
	} else if relative != "." {
		for component := range strings.SplitSeq(relative, "/") {
			if stagingBrowseName(component) {
				return MountedFolder{}, ErrBrowseHiddenFolder
			}
		}
	}
	return folderAt(root, relative), ctx.Err()
}

// FolderSuggestions returns up to five indexed child folders or matching mounts.
func (s *Session) FolderSuggestions(ctx context.Context, rootID, input string) ([]MountedFolder, error) {
	return s.browseFolderSuggestions(ctx, rootID, input, false, false)
}

func (s *Session) BrowseFolderSuggestions(ctx context.Context, rootID, input string, showHidden bool) ([]MountedFolder, error) {
	return s.browseFolderSuggestions(ctx, rootID, input, showHidden, !showHidden)
}

func (s *Session) browseFolderSuggestions(ctx context.Context, rootID, input string, showHidden, hideDotfiles bool) ([]MountedFolder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parent, leaf := filepath.Split(input)
	if parent == "" {
		parent = "."
	}
	root, relative, found := mountedPath(s.Workspace.Roots, rootID, parent)
	if !found {
		var suggestions []MountedFolder
		prefix := strings.ToLower(filepath.ToSlash(input))
		for _, root := range s.Workspace.Roots {
			if strings.HasPrefix(strings.ToLower(filepath.ToSlash(root.Path)), prefix) {
				suggestions = append(suggestions, folderAt(root, "."))
				if len(suggestions) == 5 {
					break
				}
			}
		}
		return suggestions, nil
	}
	if showHidden {
		rows, err := s.Browse(ctx, Query{RootID: root.ID, Directory: relative, Hidden: true, DirectoriesOnly: true})
		if err != nil {
			return nil, err
		}
		suggestions := make([]MountedFolder, 0, 5)
		for _, row := range rows {
			if strings.HasPrefix(strings.ToLower(row.Name), strings.ToLower(leaf)) {
				suggestions = append(suggestions, folderAt(root, row.Relative))
				if len(suggestions) == 5 {
					break
				}
			}
		}
		return suggestions, nil
	}
	query := `SELECT path FROM entries
		WHERE root = ? AND parent = ? AND directory = 1 AND instr(lower(name), lower(?)) = 1`
	if hideDotfiles {
		if _, err := s.ResolveBrowseFolder(ctx, root.ID, relative, false); err != nil {
			if errors.Is(err, ErrBrowseHiddenFolder) || errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		query += " AND substr(name,1,1) <> '.'"
	}
	rows, err := s.Catalog.db.Query(ctx, query+s.Catalog.mountFilter("root")+` ORDER BY name COLLATE NOCASE, id LIMIT 5`,
		root.ID, relative, leaf)
	if err != nil {
		return nil, err
	}
	suggestions := make([]MountedFolder, 0, len(rows.Values))
	for _, row := range rows.Values {
		suggestions = append(suggestions, folderAt(root, row[0].(string)))
	}
	return suggestions, nil
}

func folderAt(root Root, relative string) MountedFolder {
	return MountedFolder{RootID: root.ID, Relative: relative, Path: filepath.Join(root.Path, filepath.FromSlash(relative))}
}

func mountedPath(roots []Root, rootID, input string) (Root, string, bool) {
	input = filepath.FromSlash(input)
	if !filepath.IsAbs(input) {
		if !filepath.IsLocal(input) {
			return Root{}, "", false
		}
		for _, root := range roots {
			if root.ID == rootID {
				return root, filepath.ToSlash(filepath.Clean(input)), true
			}
		}
		return Root{}, "", false
	}
	var best Root
	var relative string
	for _, root := range roots {
		if len(root.Path) <= len(best.Path) {
			continue
		}
		if candidate, err := filepath.Rel(root.Path, input); err == nil && filepath.IsLocal(candidate) {
			best, relative = root, filepath.ToSlash(candidate)
		}
	}
	return best, relative, best.ID != ""
}
