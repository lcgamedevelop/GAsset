package thumbnails

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

const CacheType = "thumbnail"

type Stats struct {
	LogicalBytes        int64       `json:"logical_bytes,string"`
	GeneratedBytes      int64       `json:"generated_bytes,string"`
	DownloadedBytes     int64       `json:"downloaded_bytes,string"`
	StoredBytes         int64       `json:"stored_bytes,string"`
	Objects             int         `json:"objects,string"`
	Stages              int         `json:"stages,string"`
	Leased              int         `json:"leased,string"`
	RetainedBytes       int64       `json:"retained_bytes,string"`
	Types               []TypeStats `json:"types"`
	AllocatedBytesKnown bool        `json:"allocated_bytes_known"`
}

type TypeStats struct {
	Type            string `json:"type"`
	FormatVersion   int    `json:"format_version"`
	SoftwareVersion string `json:"software_version"`
	Enabled         bool   `json:"enabled"`
}

type Cleanup struct {
	RemovedBytes   int64 `json:"removed_bytes,string"`
	RemovedObjects int   `json:"removed_objects,string"`
	SkippedLeases  int   `json:"skipped_leases,string"`
}

type RebuildResult struct {
	Types []RebuiltType `json:"types"`
}

type RebuiltType struct {
	Type string `json:"type"`
	Mode string `json:"mode"`
}

func workspaceCachePath(id string) (string, error) {
	if !library.ValidName(id) {
		return "", errors.New("invalid workspace cache scope")
	}
	return filepath.Join("cache", "thumbnails", "workspaces", id), nil
}

// Open each owned directory separately. An application-state symlink cannot
// redirect a workspace operation onto another workspace or source directory.
func (s *Service) openWorkspaceCache(id string, create bool) (*os.Root, error) {
	path, err := workspaceCachePath(id)
	if err != nil {
		return nil, err
	}
	return s.openCacheDirectory(path, create)
}

func (s *Service) openCacheDirectory(path string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(s.stateDir)
	if err != nil {
		return nil, err
	}
	for _, component := range strings.Split(path, string(filepath.Separator)) {
		info, err := root.Lstat(component)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err = root.Mkdir(component, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				_ = root.Close()
				return nil, err
			}
			info, err = root.Lstat(component)
		}
		if err != nil {
			_ = root.Close()
			return nil, err
		}
		if !info.IsDir() {
			_ = root.Close()
			return nil, errors.New("workspace cache directory is not a managed directory")
		}
		next, err := root.OpenRoot(component)
		_ = root.Close()
		if err != nil {
			return nil, err
		}
		directory, err := next.Stat(".")
		if err != nil || !os.SameFile(info, directory) {
			_ = next.Close()
			return nil, errors.New("workspace cache directory changed")
		}
		root = next
	}
	return root, nil
}

func cacheFiles(ctx context.Context, directory *os.Root) ([]fs.FileInfo, error) {
	folder, err := directory.Open(".")
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	var files []fs.FileInfo
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := folder.ReadDir(128)
		for _, entry := range entries {
			stem, ok := strings.CutSuffix(entry.Name(), ".png")
			if !ok || len(stem) != 64 || entry.Type() != 0 {
				continue
			}
			if _, err := hex.DecodeString(stem); err != nil {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() {
				files = append(files, info)
			}
		}
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (s *Service) Stats(ctx context.Context, session *library.Session) (Stats, error) {
	end, err := session.BeginWork()
	if err != nil {
		return Stats{}, err
	}
	defer end()
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Stats{}, err
	}
	stats := Stats{Stages: s.stageCount(session.Workspace.ID), Types: []TypeStats{{Type: CacheType, FormatVersion: 2, SoftwareVersion: "thumbnail-recipe-2", Enabled: true}}}
	for _, space := range []string{generatedStore, downloadedStore} {
		store, dir, err := s.openStore(ctx, space)
		if err != nil {
			return stats, err
		}
		scope := session.Workspace.ID
		if space == downloadedStore {
			scope = ""
		}
		rows, err := store.records(ctx, scope)
		dir.Close()
		if err != nil {
			return stats, err
		}
		for _, row := range rows.Values {
			size := row[1].(int64)
			if space == generatedStore {
				stats.GeneratedBytes += size
				stats.StoredBytes += size
				stats.Objects++
				if store.pins[row[0].(string)] > 0 {
					stats.Leased++
					stats.RetainedBytes += size
				}
			} else {
				stats.DownloadedBytes += size
			}
		}
	}
	stats.LogicalBytes = stats.StoredBytes
	directory, err := s.openWorkspaceCache(session.Workspace.ID, false)
	if errors.Is(err, fs.ErrNotExist) {
		return stats, nil
	}
	if err != nil {
		return Stats{}, err
	}
	defer directory.Close()
	files, err := cacheFiles(ctx, directory)
	if err != nil {
		return Stats{}, err
	}
	for _, file := range files {
		stats.StoredBytes += file.Size()
		if s.cacheLeases[session.Workspace.ID][file.Name()] > 0 {
			stats.Leased++
			stats.RetainedBytes += file.Size()
		}
	}
	stats.GeneratedBytes = stats.StoredBytes
	stats.LogicalBytes, stats.Objects = stats.StoredBytes, stats.Objects+len(files)
	return stats, nil
}

func (s *Service) Clean(ctx context.Context, session *library.Session, enforceQuota bool) (Cleanup, error) {
	return s.removeCache(ctx, session, enforceQuota, false)
}

func (s *Service) Rebuild(ctx context.Context, session *library.Session, types []string) (RebuildResult, error) {
	for _, kind := range types {
		if kind != CacheType {
			return RebuildResult{}, errors.New("unsupported workspace cache type")
		}
	}
	_, err := s.removeCache(ctx, session, false, true)
	if err != nil {
		return RebuildResult{}, err
	}
	return RebuildResult{Types: []RebuiltType{{Type: CacheType, Mode: "on_demand"}}}, nil
}

func (s *Service) removeCache(ctx context.Context, session *library.Session, enforceQuota, rebuild bool) (Cleanup, error) {
	end, err := session.BeginWork()
	if err != nil {
		return Cleanup{}, err
	}
	defer end()
	kind := "cache.clean"
	if rebuild {
		kind = "cache.rebuild"
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	task := session.StartTask(ctx, tasks.Spec{Kind: kind, Phase: "preparing", Unit: "items"}, cancel)
	defer task.Finish()
	quota := s.Policy().QuotaBytes
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	id := session.Workspace.ID
	if err := ctx.Err(); err != nil {
		return Cleanup{}, err
	}
	if err := session.Context.Err(); err != nil {
		return Cleanup{}, err
	}
	directory, err := s.openWorkspaceCache(id, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Cleanup{}, err
	}
	if rebuild {
		s.cacheGenerations[id]++
	}
	var files []fs.FileInfo
	if directory != nil {
		defer directory.Close()
		files, err = cacheFiles(ctx, directory)
		if err != nil {
			return Cleanup{}, err
		}
	}
	slices.SortStableFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	var total int64
	for _, file := range files {
		total += file.Size()
	}
	var cleanup Cleanup
	store, dir, err := s.openStore(ctx, generatedStore)
	if err != nil {
		return cleanup, err
	}
	defer dir.Close()
	cleanup, err = store.prune(ctx, dir, id, "", max(0, quota-total), cacheItemCount, 0, !enforceQuota)
	if err != nil {
		return cleanup, err
	}
	if rebuild {
		if _, err := store.db.Execute(ctx, "DELETE FROM refs WHERE scope=?", id); err != nil {
			return cleanup, err
		}
	}
	for index, file := range files {
		task.Update("cleaning", int64(index), int64(len(files)))
		if err := ctx.Err(); err != nil {
			return cleanup, err
		}
		if err := session.Context.Err(); err != nil {
			return cleanup, err
		}
		if enforceQuota && total <= quota {
			break
		}
		if !rebuild && s.cacheLeases[id][file.Name()] > 0 {
			cleanup.SkippedLeases++
			continue
		}
		if err := directory.Remove(file.Name()); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return cleanup, err
		}
		cleanup.RemovedObjects++
		cleanup.RemovedBytes += file.Size()
		total -= file.Size()
	}
	return cleanup, nil
}

func (s *Service) cacheLease(workspace, name string) (uint64, func()) {
	s.cacheMu.Lock()
	generation := s.cacheGenerations[workspace]
	leases := s.cacheLeases[workspace]
	if leases == nil {
		leases = make(map[string]int)
		s.cacheLeases[workspace] = leases
	}
	leases[name]++
	s.cacheMu.Unlock()
	return generation, func() {
		s.cacheMu.Lock()
		defer s.cacheMu.Unlock()
		leases[name]--
		if leases[name] == 0 {
			delete(leases, name)
		}
		if len(leases) == 0 {
			delete(s.cacheLeases, workspace)
		}
	}
}
