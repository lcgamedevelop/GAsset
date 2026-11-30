package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var ErrBrowseHiddenFolder = errors.New("folder is hidden in the current browse view")

type BrowseTotals struct {
	Files   int64 `json:"files"`
	Folders int64 `json:"folders"`
	Bytes   int64 `json:"bytes"`
}

type BrowsePage struct {
	Entries []Entry      `json:"entries"`
	Totals  BrowseTotals `json:"totals"`
	Matched int64        `json:"matched"`
}

// Browse lists a folder through the live source when hidden entries are
// requested. Entries absent from the index are display-only path references.
func (s *Session) Browse(ctx context.Context, query Query) ([]Entry, error) {
	if query.Hidden {
		entries, err := s.browseLiveFolder(ctx, query, nil)
		return browsePageEntries(entries, query), err
	}
	page, err := s.BrowsePage(ctx, query)
	return page.Entries, err
}

// BrowsePage reports directory totals independently of the matched, paged rows.
func (s *Session) BrowsePage(ctx context.Context, query Query) (BrowsePage, error) {
	var page BrowsePage
	if query.Hidden {
		entries, err := s.browseLiveFolder(ctx, query, &page.Totals)
		page.Entries, page.Matched = browsePageEntries(entries, query), int64(len(entries))
		return page, err
	}
	query.HideDotfiles = true
	if query.RootID != "" {
		if _, err := s.ResolveBrowseFolder(ctx, query.RootID, browseDirectory(query.Directory), false); err != nil {
			return BrowsePage{}, err
		}
	}
	links, err := s.browseLocalLinks(ctx, query)
	if err != nil {
		return BrowsePage{}, err
	}
	if len(links) > 0 {
		return s.mergeBrowseLinks(ctx, query, links)
	}
	if page.Totals, err = s.Catalog.DirectoryTotals(ctx, query.RootID, query.Directory); err != nil {
		return BrowsePage{}, err
	}
	if page.Entries, err = s.Catalog.List(ctx, query); err != nil {
		return BrowsePage{}, err
	}
	if query.Offset == 0 && query.Limit <= 0 {
		page.Matched = int64(len(page.Entries))
	} else {
		page.Matched, err = s.Catalog.countMatches(ctx, query)
	}
	return page, err
}

func (s *Session) browseLiveFolder(ctx context.Context, query Query, totals *BrowseTotals) ([]Entry, error) {
	sort := query.Sort.Normalized()
	if err := sort.Validate(); err != nil {
		return nil, err
	}
	directory := browseDirectory(query.Directory)
	if query.RootID == "" || filepath.IsAbs(filepath.FromSlash(directory)) {
		return nil, errors.New("select a mounted folder for hidden browsing")
	}
	root, relative, found := mountedPath(s.Workspace.Roots, query.RootID, directory)
	if !found || relative != directory {
		return nil, errors.New("path is outside the workspace")
	}
	for component := range strings.SplitSeq(relative, "/") {
		if stagingBrowseName(component) {
			return nil, ErrBrowseHiddenFolder
		}
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, relative); err != nil {
		return nil, err
	}
	global, workspace, err := s.browseRules(ctx)
	if err != nil {
		return nil, err
	}
	matcher := newIgnoreScan(mount, root.ID, global, workspace)
	inherited := matcher.ignoredAncestor(relative) != ""
	files, err := s.liveFolder(ctx, mount, root, relative, matcher, inherited, query, totals)
	if err != nil {
		return nil, err
	}
	sortBrowseEntries(files, sort)
	return files, ctx.Err()
}

func browsePageEntries(files []Entry, query Query) []Entry {
	if query.Offset > 0 {
		files = files[min(query.Offset, len(files)):]
	}
	if query.Limit > 0 {
		files = files[:min(query.Limit, len(files))]
	}
	return files
}

func browseDirectory(relative string) string {
	if relative == "" {
		return "."
	}
	return relative
}

func (s *Session) browseRules(ctx context.Context) (GlobalIgnores, WorkspaceIgnores, error) {
	global := DefaultGlobalIgnores()
	if s.globalIgnores != nil {
		global = s.globalIgnores()
	}
	workspace, err := s.WorkspaceIgnores(ctx)
	return global, workspace, err
}

func (s *Session) liveFolder(ctx context.Context, mount *os.Root, root Root, relative string,
	matcher *ignoreScan, inherited bool, query Query, totals *BrowseTotals) ([]Entry, error) {
	folder, err := mount.Open(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	if info, err := folder.Stat(); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fs.ErrNotExist
	}
	byPath := make(map[string]Entry)
	if !inherited {
		indexed, err := s.Catalog.List(ctx, Query{RootID: root.ID, Directory: relative})
		if err != nil {
			return nil, err
		}
		for _, row := range indexed {
			byPath[row.Relative] = row
		}
	}
	var result []Entry
	search := strings.ToLower(strings.TrimSpace(query.Search))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, readErr := folder.ReadDir(256)
		for _, item := range items {
			name := item.Name()
			matchesName := strings.Contains(strings.ToLower(name), search) && (!query.DirectoriesOnly || item.IsDir())
			if stagingBrowseName(name) || (!matchesName && totals == nil) {
				continue
			}
			entryPath := path.Join(relative, name)
			ignored := inherited || matcher.entryIgnored(entryPath, item.IsDir())
			if item.Type()&os.ModeSymlink != 0 {
				if totals != nil && !ignored {
					totals.Files++
				}
				entry := symlinkBrowseEntry(root, entryPath, name, ignored)
				if matchesName && matchesBrowseType(entry, query) {
					result = append(result, entry)
				}
				continue
			}
			entry, indexed := byPath[entryPath]
			info, err := item.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				continue
			}
			if totals != nil && !ignored {
				if info.IsDir() {
					totals.Folders++
				} else {
					totals.Files++
					totals.Bytes += info.Size()
				}
			}
			if !matchesName {
				continue
			}
			if ignored || !indexed || entry.Directory != info.IsDir() {
				entry = s.liveEntry(root, entryPath, info, ignored)
			} else if !entry.Directory {
				entry.Size = info.Size()
			}
			entry.Modified = info.ModTime().UnixNano()
			entry.Hidden = strings.HasPrefix(name, ".")
			if !matchesBrowseType(entry, query) {
				continue
			}
			result = append(result, entry)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return result, nil
}

func stagingBrowseName(name string) bool {
	return strings.HasPrefix(name, ".gasset-")
}

func matchesBrowseType(entry Entry, query Query) bool {
	if query.KeepFolders && entry.Directory {
		return true
	}
	return (query.Provider == "" || query.Provider == entry.Type.Provider) &&
		(len(query.Types) == 0 || slices.Contains(query.Types, entry.Type.ID)) &&
		(len(query.Extensions) == 0 || !entry.Directory && matchesExtension(entry.Name, query.Extensions, query.MatchExtensionCase))
}

func browsePathID(rootID, relative string) int64 {
	digest := sha256.Sum256([]byte(rootID + "\x00" + relative))
	// Negative IDs cannot be mistaken for a writable indexed asset.
	return -1 - int64(binary.BigEndian.Uint64(digest[:])>>12)
}

func symlinkBrowseEntry(root Root, relative, name string, ignored bool) Entry {
	return Entry{ID: browsePathID(root.ID, relative), RootID: root.ID, Relative: relative, Name: name,
		Symlink: true, Ignored: ignored, Hidden: strings.HasPrefix(name, "."), Type: UnregisteredType(name)}
}

func (s *Session) liveEntry(root Root, relative string, info fs.FileInfo, ignored bool) Entry {
	id := browsePathID(root.ID, relative)
	entry := Entry{ID: id, RootID: root.ID, Relative: relative, Name: info.Name(), Directory: info.IsDir(), Ignored: ignored}
	switch {
	case entry.Directory:
		entry.Type = FileType{ID: "folder", Label: "Folder", Provider: "Files"}
		if ignored {
			entry.Folder = &FolderSummary{State: FolderReady}
		}
	default:
		entry.Type = UnregisteredType(relative)
		entry.Size = info.Size()
		if !ignored && s.classify != nil {
			entry.Type = s.classify(relative)
		}
	}
	return entry
}

func sortBrowseEntries(entries []Entry, spec SortSpec) {
	slices.SortFunc(entries, func(a, b Entry) int {
		if spec.FoldersFirst && a.Directory != b.Directory {
			if a.Directory {
				return -1
			}
			return 1
		}
		var result int
		switch spec.Field {
		case SortName:
			result = cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case SortType:
			result = cmp.Compare(strings.ToLower(a.Type.ID), strings.ToLower(b.Type.ID))
		case SortSize:
			aSize, aReady := browseSize(a)
			bSize, bReady := browseSize(b)
			if aReady != bReady {
				if aReady {
					return -1
				}
				return 1
			}
			result = cmp.Compare(aSize, bSize)
		case SortModified:
			result = cmp.Compare(a.Modified, b.Modified)
		}
		if result != 0 && spec.Descending {
			return -result
		}
		if result == 0 {
			result = cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}
		if result == 0 {
			result = cmp.Compare(a.ID, b.ID)
		}
		return result
	})
}

func browseSize(entry Entry) (int64, bool) {
	if entry.Ignored {
		return 0, true
	}
	if !entry.Directory {
		return entry.Size, true
	}
	if entry.Folder == nil {
		return 0, false
	}
	return entry.Folder.Bytes, entry.Folder.State == FolderReady
}
