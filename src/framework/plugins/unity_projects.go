package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const unityAppliedDocument = "unity-ignore-defaults"

type UnityProject struct {
	RootID    string `json:"root_id"`
	Directory string `json:"directory"`
}

type UnityProjects struct {
	Projects []UnityProject `json:"projects"`
	Complete bool           `json:"complete"`
}

type UnityApply struct {
	Found bool `json:"found"`
	Added int  `json:"added"`
}

func (s *UnityService) enabled() bool {
	s.host.mu.RLock()
	defer s.host.mu.RUnlock()
	for _, provider := range s.host.packages {
		if provider.ID == "unity" {
			return provider.Builtin && provider.Active()
		}
	}
	return false
}

func (s *UnityService) Projects(ctx context.Context, session *library.Session) (UnityProjects, error) {
	if !s.enabled() {
		return UnityProjects{}, errors.New("Unity plugin is disabled")
	}
	return discoverUnityProjects(ctx, session)
}

func discoverUnityProjects(ctx context.Context, session *library.Session) (UnityProjects, error) {
	result := UnityProjects{Projects: []UnityProject{}, Complete: !session.Status().Running}
	roots := make(map[string]*os.Root, len(session.Workspace.Roots))
	defer func() {
		for _, root := range roots {
			_ = root.Close()
		}
	}()
	for _, mount := range session.Workspace.Roots {
		if err := ctx.Err(); err != nil {
			return UnityProjects{}, err
		}
		root, err := os.OpenRoot(mount.Path)
		if err != nil {
			result.Complete = false
			continue
		}
		roots[mount.ID] = root
		if probeUnityProject(root, "") {
			result.Projects = append(result.Projects, UnityProject{RootID: mount.ID})
		}
	}
	query := library.Query{Search: "ProjectVersion.txt", Limit: 100}
	for cursor := ""; ; {
		page, err := session.Catalog.ListPage(ctx, query, cursor)
		if err != nil {
			return UnityProjects{}, err
		}
		result.Complete = result.Complete && page.Complete
		for _, entry := range page.Entries {
			if entry.Directory || entry.Name != "ProjectVersion.txt" || path.Base(path.Dir(entry.Relative)) != "ProjectSettings" {
				continue
			}
			directory := path.Dir(path.Dir(entry.Relative))
			if root := roots[entry.RootID]; directory != "." && root != nil && probeUnityProject(root, directory) {
				result.Projects = append(result.Projects, UnityProject{RootID: entry.RootID, Directory: directory})
			}
		}
		if page.Cursor == "" {
			break
		}
		cursor = page.Cursor
	}
	slices.SortFunc(result.Projects, func(a, b UnityProject) int {
		if a.RootID != b.RootID {
			return strings.Compare(a.RootID, b.RootID)
		}
		return strings.Compare(a.Directory, b.Directory)
	})
	return result, nil
}

func probeUnityProject(root *os.Root, directory string) bool {
	for _, dir := range []string{"Assets", "ProjectSettings"} {
		entry, err := root.Lstat(filepath.FromSlash(path.Join(directory, dir)))
		if err != nil || !entry.IsDir() {
			return false
		}
	}
	marker, err := root.Lstat(filepath.FromSlash(path.Join(directory, "ProjectSettings/ProjectVersion.txt")))
	return err == nil && marker.Mode().IsRegular()
}

func validUnityProject(project UnityProject) bool {
	return project.RootID != "" && (project.Directory == "" ||
		fs.ValidPath(project.Directory) && project.Directory != "." &&
			!strings.ContainsAny(project.Directory, "\\\x00") && len(project.Directory) <= 4096)
}

func (s *UnityService) ApplyIgnores(ctx context.Context, session *library.Session, project UnityProject) (UnityApply, error) {
	settings, _, err := s.Settings()
	if err != nil {
		return UnityApply{}, err
	}
	return s.apply(ctx, session, project, settings.Patterns, false)
}

func (s *UnityService) apply(ctx context.Context, session *library.Session, project UnityProject, patterns []string, automatic bool) (UnityApply, error) {
	if !s.enabled() {
		return UnityApply{}, errors.New("Unity plugin is disabled")
	}
	if !validUnityProject(project) {
		return UnityApply{}, errors.New("invalid Unity project directory")
	}
	folder, err := session.ResolveFolder(ctx, project.RootID, path.Join(".", project.Directory))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UnityApply{}, nil
		}
		return UnityApply{}, err
	}
	root, err := os.OpenRoot(folder.Path)
	if err != nil {
		return UnityApply{}, err
	}
	verified := probeUnityProject(root, "")
	_ = root.Close()
	if !verified {
		return UnityApply{}, nil
	}
	key, _ := json.Marshal([2]string{project.RootID, project.Directory})
	keys, revision, err := readAppliedUnity(ctx, session)
	if err != nil {
		return UnityApply{}, err
	}
	if automatic && slices.Contains(keys, string(key)) {
		return UnityApply{Found: true}, nil
	}
	added, err := mergeUnityIgnores(ctx, session, project, patterns)
	result := UnityApply{Found: true, Added: added}
	if err != nil {
		return result, err
	}
	for range 3 {
		if slices.Contains(keys, string(key)) {
			return result, nil
		}
		body, err := json.Marshal(append(keys, string(key)))
		if err != nil {
			return result, err
		}
		err = session.Catalog.WritePluginDocument(ctx, unityOwner, unityAppliedDocument, revision, body)
		if !errors.Is(err, library.ErrPluginDocumentConflict) {
			return result, err
		}
		keys, revision, err = readAppliedUnity(ctx, session)
		if err != nil {
			return result, err
		}
	}
	return result, library.ErrPluginDocumentConflict
}

func readAppliedUnity(ctx context.Context, session *library.Session) ([]string, int64, error) {
	body, revision, err := session.Catalog.ReadPluginDocument(ctx, unityOwner, unityAppliedDocument)
	var keys []string
	if err == nil && len(body) > 0 {
		err = json.Unmarshal(body, &keys)
	}
	return keys, revision, err
}

func mergeUnityIgnores(ctx context.Context, session *library.Session, project UnityProject, patterns []string) (int, error) {
	for range 3 {
		policy, err := session.WorkspaceIgnores(ctx)
		if err != nil {
			return 0, err
		}
		present := make(map[library.IgnorePattern]bool, len(policy.Patterns))
		for _, rule := range policy.Patterns {
			present[rule] = true
		}
		missing := make([]library.IgnorePattern, 0, len(patterns))
		for _, pattern := range patterns {
			rule := library.IgnorePattern{RootID: project.RootID, Directory: project.Directory, Pattern: pattern}
			if !present[rule] {
				present[rule] = true
				missing = append(missing, rule)
			}
		}
		if len(missing) == 0 {
			return 0, nil
		}
		policy.Revision = library.NextIgnoreRevision(policy.Revision)
		policy.Patterns = append(missing, policy.Patterns...)
		if err := session.ReplaceWorkspaceIgnores(ctx, policy); err == nil {
			return len(missing), nil
		} else if !errors.Is(err, library.ErrPluginDocumentConflict) {
			return 0, err
		}
	}
	return 0, library.ErrPluginDocumentConflict
}

func (s *UnityService) Track(session *library.Session) {
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	s.mu.Lock()
	s.sessions[session] = struct{}{}
	s.mu.Unlock()
	go func() {
		defer end()
		defer func() {
			s.mu.Lock()
			delete(s.sessions, session)
			s.mu.Unlock()
		}()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		catalogRevision := int64(-1)
		var configRevision uint64
		for {
			ctx := session.Context
			settings, revision, err := s.Settings()
			if err == nil && settings.AutoDetect && settings.AutoIgnore && s.enabled() && !session.Status().Running {
				catalog, err := session.Catalog.Revision(ctx)
				if err == nil && (catalog != catalogRevision || revision != configRevision) {
					projects, err := discoverUnityProjects(ctx, session)
					if err == nil {
						catalogRevision, configRevision = catalog, revision
						for _, project := range projects.Projects {
							_, _ = s.apply(ctx, session, project, settings.Patterns, true)
						}
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
