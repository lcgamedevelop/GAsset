package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// BrowseReferences loads ordered rows, initial indexed metadata, and live
// link metadata for a Files pane without publishing the links as assets.
func (s *Session) BrowseReferences(ctx context.Context, query Query, initialLimit int, additionalNames ...string) ([]Reference, []Entry, BrowseTotals, error) {
	wanted := make(map[string]struct{}, len(additionalNames))
	for _, name := range additionalNames {
		wanted[name] = struct{}{}
	}
	if query.Hidden {
		page, err := s.BrowsePage(ctx, query)
		if err != nil {
			return nil, nil, BrowseTotals{}, err
		}
		refs, entries := browseEntryReferences(page.Entries, len(page.Entries), nil)
		return refs, entries, page.Totals, nil
	}
	links, err := s.browseLocalLinks(ctx, query)
	if err != nil {
		return nil, nil, BrowseTotals{}, err
	}
	if len(links) > 0 {
		page, err := s.mergeBrowseLinks(ctx, query, links)
		if err != nil {
			return nil, nil, BrowseTotals{}, err
		}
		refs, metadata := browseEntryReferences(page.Entries, initialLimit, wanted)
		return refs, metadata, page.Totals, nil
	}
	s.Catalog.stateMu.RLock()
	defer s.Catalog.stateMu.RUnlock()
	totals, err := s.Catalog.DirectoryTotals(ctx, query.RootID, query.Directory)
	if err != nil {
		return nil, nil, BrowseTotals{}, err
	}
	refs, err := s.Catalog.Ordered(ctx, query)
	if err != nil {
		return nil, nil, BrowseTotals{}, err
	}
	limit := max(0, min(initialLimit, len(refs)))
	metadataRefs := refs[:limit]
	if len(wanted) != 0 {
		metadataRefs = slices.Clone(metadataRefs)
		for _, ref := range refs[limit:] {
			if _, ok := wanted[ref.Name]; ok {
				metadataRefs = append(metadataRefs, ref)
			}
		}
	}
	metadata, err := s.Catalog.Read(ctx, metadataRefs)
	return refs, metadata, totals, err
}

func browseEntryReferences(entries []Entry, limit int, wanted map[string]struct{}) ([]Reference, []Entry) {
	refs := make([]Reference, 0, len(entries))
	metadata := make([]Entry, 0, min(max(0, limit), len(entries)))
	for i, entry := range entries {
		refs = append(refs, entry.Reference())
		_, needed := wanted[entry.Name]
		if i < limit || entry.Symlink || needed {
			metadata = append(metadata, entry)
		}
	}
	return refs, metadata
}

func (s *Session) mergeBrowseLinks(ctx context.Context, query Query, links map[string]Entry) (BrowsePage, error) {
	sort := query.Sort.Normalized()
	entries, err := s.Catalog.List(ctx, Query{RootID: query.RootID, Roots: query.Roots, Directory: query.Directory, Sort: sort})
	if err != nil {
		return BrowsePage{}, err
	}
	search := strings.ToLower(strings.TrimSpace(query.Search))
	var totals BrowseTotals
	matched := entries[:0]
	collect := func(entry Entry) {
		if !entry.Ignored {
			if entry.Directory {
				totals.Folders++
			} else {
				totals.Files++
				totals.Bytes += entry.Size
			}
		}
		if entry.Ignored || query.HideDotfiles && entry.Hidden || query.DirectoriesOnly && !entry.Directory ||
			!strings.Contains(strings.ToLower(entry.Name), search) || !matchesBrowseType(entry, query) {
			return
		}
		matched = append(matched, entry)
	}
	// A newly created link can replace an indexed file before the next scan.
	// The live link owns that path, even if the current filter hides its row.
	for _, entry := range entries {
		if _, replaced := links[entry.Relative]; !replaced {
			collect(entry)
		}
	}
	for _, link := range links {
		collect(link)
	}
	sortBrowseEntries(matched, sort)
	return BrowsePage{Entries: browsePageEntries(matched, query), Totals: totals, Matched: int64(len(matched))}, nil
}

func (s *Session) browseLocalLinks(ctx context.Context, query Query) (map[string]Entry, error) {
	if query.RootID == "" || len(query.Roots) > 0 && !slices.Contains(query.Roots, query.RootID) {
		return nil, nil
	}
	directory := browseDirectory(query.Directory)
	if filepath.IsAbs(filepath.FromSlash(directory)) {
		return nil, errors.New("browse directory must be relative to the mount")
	}
	root, relative, ok := mountedPath(s.Workspace.Roots, query.RootID, directory)
	if !ok || relative != directory {
		return nil, errors.New("path is outside the workspace")
	}
	mount, err := openPhysicalMount(root)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, relative); err != nil {
		return nil, err
	}
	folder, err := openLinkDirectory(mount, filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	info, err := folder.Stat()
	if err != nil {
		return nil, err
	}
	key := [2]string{root.ID, relative}
	names, epoch, cached := s.browseLinks.lookup(key, info)
	if !cached {
		names, err = readLinkNames(ctx, folder)
		if err != nil {
			return nil, err
		}
		current, err := folder.Stat()
		if err != nil {
			return nil, err
		}
		s.browseLinks.remember(key, info, current, names, epoch)
	}
	if len(names) == 0 {
		return nil, ctx.Err()
	}
	global, workspace, err := s.browseRules(ctx)
	if err != nil {
		return nil, err
	}
	matcher := newIgnoreScan(mount, root.ID, global, workspace)
	if matcher.ignoredAncestor(relative) != "" {
		return nil, ErrBrowseHiddenFolder
	}
	links := make(map[string]Entry, len(names))
	for _, name := range names {
		entryPath := path.Join(relative, name)
		links[entryPath] = symlinkBrowseEntry(root, entryPath, name, matcher.entryIgnored(entryPath, false))
	}
	return links, ctx.Err()
}

func readLinkNames(ctx context.Context, folder *os.File) ([]string, error) {
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, readErr := folder.ReadDir(256)
		for _, item := range items {
			if item.Type()&os.ModeSymlink != 0 && !stagingBrowseName(item.Name()) {
				names = append(names, item.Name())
			}
		}
		if errors.Is(readErr, io.EOF) {
			return names, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}

// ResolveBrowseLink rechecks the mounted link itself. Explicit native Open
// may use its canonical target when the target is also inside this mount.
// Copy Path and Reveal can use the unchanged lexical link without following it.
func (r Root) ResolveBrowseLink(entry Entry, follow bool) (string, error) {
	if !entry.Symlink || entry.RootID != r.ID || entry.ID != browsePathID(r.ID, entry.Relative) ||
		!validIgnorePath(entry.Relative) || !filepath.IsLocal(filepath.FromSlash(entry.Relative)) {
		return "", errors.New("invalid mounted link entry")
	}
	for component := range strings.SplitSeq(entry.Relative, "/") {
		if stagingBrowseName(component) {
			return "", errors.New("link is outside the browse scope")
		}
	}
	mount, err := openPhysicalMount(r)
	if err != nil {
		return "", err
	}
	defer mount.Close()
	if err := verifyScanDirectory(mount, path.Dir(entry.Relative)); err != nil {
		return "", err
	}
	link, err := mount.Lstat(filepath.FromSlash(entry.Relative))
	if err != nil {
		return "", err
	}
	if link.Mode()&os.ModeSymlink == 0 {
		return "", errors.New("symbolic link changed; refresh the library")
	}
	if !follow {
		return filepath.Join(r.Path, filepath.FromSlash(entry.Relative)), nil
	}
	target, err := r.Resolve(entry.Relative)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(r.Path, target)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errors.New("symbolic link target is outside the workspace")
	}
	info, err := mount.Stat(relative)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	return target, nil
}

func openPhysicalMount(root Root) (*os.Root, error) {
	info, err := os.Lstat(root.Path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("mounted folder was replaced")
	}
	mount, err := os.OpenRoot(root.Path)
	if err != nil {
		return nil, err
	}
	opened, err := mount.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = mount.Close()
		return nil, errors.New("mounted folder changed during access")
	}
	return mount, nil
}
