package gitproject

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

// The workspace endpoint has a 512 KiB response limit. The tool result is
// included as structured JSON and text, so leave room for both encodings.
const discoveryPageBytes = 96 << 10
const discoveryPageEntries = 32_768

type DiscoveryCursor struct {
	RootID              string `json:"root_id"`
	Entry               string `json:"entry"`
	Generation          string `json:"provider_generation"`
	WorkspaceGeneration string `json:"workspace_generation"`
}

type Discovered struct {
	Candidate
	Registered bool `json:"registered"`
}

type DiscoveryPage struct {
	Repositories []Discovered     `json:"repositories"`
	Unreadable   int              `json:"unreadable_directories"`
	Next         *DiscoveryCursor `json:"next,omitempty"`
}

// Discover walks workspace directories in mount order and reaches worktrees
// directly from their .git markers, including worktrees absent from the index.
func (p Projects) Discover(ctx context.Context, after *DiscoveryCursor) (DiscoveryPage, error) {
	ctx, done, err := p.workspaceWork(ctx)
	if err != nil {
		return DiscoveryPage{}, err
	}
	defer done()
	marker := p.driver().marker()

	roots := p.Session.Workspace.Roots
	var start int
	if after != nil {
		if after.Generation != p.Generation || after.WorkspaceGeneration != p.Session.Generation {
			return DiscoveryPage{}, ErrVersionConflict
		}
		start = -1
		for i, root := range roots {
			if root.ID == after.RootID {
				start = i
				break
			}
		}
		if start < 0 || !fs.ValidPath(after.Entry) || !filepath.IsLocal(filepath.FromSlash(after.Entry)) || len(after.Entry) > 4096 {
			return DiscoveryPage{}, ErrInvalidPath
		}
	}
	state, _, err := p.read(ctx)
	if err != nil {
		return DiscoveryPage{}, err
	}
	registered := make(map[string]bool, len(state.Repositories))
	for _, repository := range state.Repositories {
		registered[repository.Identity] = true
	}
	mounts := make(map[string]bool, len(roots))
	for _, root := range roots {
		mounts[filepath.Clean(root.Path)] = true
	}
	result := DiscoveryPage{Repositories: []Discovered{}}
	seen := make(map[string]bool)
	var last DiscoveryCursor
	var entries, bytes int
	deadline := time.Now().Add(12 * time.Second)
	for i := start; i < len(roots); i++ {
		if err := ctx.Err(); err != nil {
			return DiscoveryPage{}, err
		}
		root := roots[i]
		mount, err := root.OpenPhysical()
		if err != nil {
			result.Unreadable++
			continue
		}
		previous := ""
		if i == start && after != nil {
			previous = after.Entry
		}
		previousKey := discoveryPathKey(previous)
		err = fs.WalkDir(mount.FS(), ".", func(relative string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if previous != "" && discoveryPathKey(relative) <= previousKey {
				if walkErr == nil && entry.IsDir() && relative != "." &&
					(repositoryMetadata(entry.Name()) || relative != previous && !strings.HasPrefix(previous, relative+"/")) {
					return fs.SkipDir
				}
				return nil
			}
			if last.Entry != "" && (entries >= discoveryPageEntries || time.Now().After(deadline)) {
				result.Next = &last
				return fs.SkipAll
			}
			if walkErr != nil {
				result.Unreadable++
				return nil
			}
			if len(relative) > 4096 || !utf8.ValidString(relative) || !filepath.IsLocal(filepath.FromSlash(relative)) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			absolute := filepath.Join(root.Path, filepath.FromSlash(relative))
			if entry.IsDir() && relative != "." && mounts[absolute] {
				return fs.SkipDir
			}
			if entry.Name() == marker && (entry.IsDir() || marker == ".git" && entry.Type().IsRegular()) {
				folder, err := p.resolveMountedFolder(ctx, "", filepath.Dir(absolute))
				if err == nil && folder.RootID == root.ID {
					candidate, err := p.inspectWorktree(ctx, folder)
					if err == sdk.SvnClientUnavailable {
						return err
					}
					if err == nil && !seen[candidate.Identity] {
						found := Discovered{Candidate: candidate, Registered: registered[candidate.Identity]}
						data, err := json.Marshal(found)
						if err != nil {
							return err
						}
						if len(result.Repositories) > 0 && bytes+len(data)+1 > discoveryPageBytes {
							result.Next = &last
							return fs.SkipAll
						}
						seen[candidate.Identity] = true
						result.Repositories = append(result.Repositories, found)
						bytes += len(data) + 1
					}
				}
			}
			entries++
			last = DiscoveryCursor{
				RootID: root.ID, Entry: relative, Generation: p.Generation, WorkspaceGeneration: p.Session.Generation,
			}
			if entry.IsDir() && repositoryMetadata(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		})
		_ = mount.Close()
		if err != nil {
			return DiscoveryPage{}, err
		}
		if result.Next != nil {
			break
		}
	}
	return result, p.ready(ctx)
}

func repositoryMetadata(name string) bool { return name == ".git" || name == ".svn" }

// WalkDir visits one component at a time. A separator ordered before filename
// characters keeps a directory's descendants ahead of later siblings.
func discoveryPathKey(relative string) string {
	if relative == "." {
		return ""
	}
	return strings.ReplaceAll(relative, "/", "\x00")
}

func sortDiscovered(repositories []Discovered) {
	slices.SortFunc(repositories, func(a, b Discovered) int {
		return strings.Compare(a.RootPath, b.RootPath)
	})
}
