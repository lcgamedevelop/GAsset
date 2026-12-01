package gitproject

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	git "github.com/go-git/go-git/v5"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/plugins/gitworker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const ProviderID = "git"
const storageID = "gasset.git"
const documentName = "repositories"

type directoryInput struct {
	RootID       string `json:"root_id" jsonschema:"mounted root ID containing the selected folder"`
	RelativePath string `json:"relative_path" jsonschema:"folder path relative to its mount"`
}

type Candidate struct {
	RootID              string  `json:"root_id"`
	RelativePath        string  `json:"relative_path"`
	RootPath            string  `json:"root_path"`
	Name                string  `json:"name"`
	Identity            string  `json:"identity"`
	Generation          string  `json:"provider_generation"`
	WorkspaceGeneration string  `json:"workspace_generation"`
	Backend             Backend `json:"-"`
}

type Repository struct {
	ID           string `json:"repo_id"`
	RootID       string `json:"root_id"`
	RelativePath string `json:"relative_path"`
	Name         string `json:"name"`
	Identity     string `json:"identity"`
}

type Registered struct {
	Repository
	RootPath  string  `json:"root_path,omitempty"`
	Available bool    `json:"available"`
	Error     string  `json:"error,omitempty"`
	Backend   Backend `json:"-"`
}

type List struct {
	Repositories []Registered `json:"repositories"`
	Selected     string       `json:"selected_repo_id"`
}

type registry struct {
	Version      int          `json:"version"`
	Repositories []Repository `json:"repositories"`
}

const (
	ErrInvalidPath     = sdk.GitInvalidPath
	ErrPathTooLong     = sdk.GitPathTooLong
	ErrPermission      = sdk.GitPermission
	ErrMissing         = sdk.GitMissing
	ErrNotRepository   = sdk.GitNotRepository
	ErrVersionConflict = sdk.GitVersionConflict
	ErrProviderClosed  = sdk.GitProviderClosed
	ErrStorage         = sdk.GitStorage
)

type Projects struct {
	Session     *library.Session
	Providers   *plugins.Host
	Generation  string
	Files       *library.Files
	comparisons *gitComparisons
	backend     Backend
}

type expectedGenerationKey struct{}

func (p Projects) workspaceWork(ctx context.Context) (context.Context, func(), error) {
	if err := p.ready(ctx); err != nil {
		return nil, nil, err
	}
	end, err := p.Session.BeginWork()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.Session.Context, cancel)
	return ctx, func() {
		stop()
		cancel()
		end()
	}, nil
}

func (p Projects) ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.Session == nil || p.Session.Context.Err() != nil {
		return ErrProviderClosed
	}
	if expected, _ := ctx.Value(expectedGenerationKey{}).(string); expected != "" && expected != p.Generation {
		return sdk.GitStaleOwner
	}
	current, enabled := p.Providers.Find(ProviderID)
	if !enabled || current.Generation != p.Generation || !p.Providers.ScopeAvailable(p.Session.Scope()) {
		return ErrProviderClosed
	}
	if p.backend == SVN && !sdk.SupportsSVN(current.Actions) {
		return ErrProviderClosed
	}
	return nil
}

// Inspect validates the selected folder and finds the deepest containing worktree.
func (p Projects) Inspect(ctx context.Context, rootID, input string) (Candidate, error) {
	if err := p.ready(ctx); err != nil {
		return Candidate{}, err
	}
	if input == "" {
		return Candidate{}, ErrInvalidPath
	}
	if len(input) > 4096 || !utf8.ValidString(input) || strings.ContainsRune(input, 0) {
		return Candidate{}, ErrPathTooLong
	}
	if rootID != "" && !filepath.IsLocal(filepath.FromSlash(input)) ||
		rootID == "" && !filepath.IsAbs(input) {
		return Candidate{}, ErrInvalidPath
	}
	folder, err := p.resolveMountedFolder(ctx, rootID, input)
	if err != nil {
		return Candidate{}, err
	}
	for root := folder.Path; ; root = filepath.Dir(root) {
		mounted, err := p.resolveMountedFolder(ctx, "", root)
		if err != nil {
			if errors.Is(err, ErrPermission) {
				return Candidate{}, ErrNotRepository
			}
			return Candidate{}, err
		}
		candidate, err := p.inspectWorktree(ctx, mounted)
		if !errors.Is(err, ErrNotRepository) || filepath.Dir(root) == root {
			return candidate, err
		}
	}
}

func (p Projects) resolveMountedFolder(ctx context.Context, rootID, input string) (library.MountedFolder, error) {
	folder, err := p.Session.ResolveFolder(ctx, rootID, input)
	switch {
	case err == nil:
		return folder, nil
	case ctx.Err() != nil:
		return library.MountedFolder{}, ctx.Err()
	case errors.Is(err, fs.ErrNotExist):
		return library.MountedFolder{}, ErrMissing
	default:
		return library.MountedFolder{}, ErrPermission
	}
}

func (p Projects) inspectWorktree(ctx context.Context, folder library.MountedFolder) (Candidate, error) {
	mount, err := p.openMountedWorktree(folder)
	if err != nil {
		return Candidate{}, err
	}
	defer mount.Close()
	identity, err := p.driver().inspect(ctx, p, folder, mount)
	if err != nil {
		return Candidate{}, err
	}
	return Candidate{
		RootID: folder.RootID, RelativePath: folder.Relative, RootPath: folder.Path,
		Name: filepath.Base(folder.Path), Identity: identity, Generation: p.Generation,
		WorkspaceGeneration: p.Session.Generation,
	}, nil
}

func (p Projects) openMountedWorktree(folder library.MountedFolder) (*os.Root, error) {
	for _, root := range p.Session.Workspace.Roots {
		if root.ID != folder.RootID {
			continue
		}
		mount, err := root.OpenPhysical()
		if err != nil {
			return nil, err
		}
		defer mount.Close()
		return mount.OpenRoot(filepath.FromSlash(folder.Relative))
	}
	return nil, ErrPermission
}

func inspectGit(ctx context.Context, p Projects, folder library.MountedFolder, mount *os.Root) (string, error) {
	marker, err := mount.Lstat(".git")
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotRepository
	}
	if err != nil {
		return "", err
	}
	if !marker.IsDir() && !marker.Mode().IsRegular() {
		return "", ErrPermission
	}
	if marker.Mode().IsRegular() {
		if err := p.checkGitDirectory(ctx, folder.Path); err != nil {
			return "", err
		}
	}
	repository, err := gitworker.OpenWorktree(folder.Path)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return "", ErrNotRepository
	}
	if err != nil {
		return "", err
	}
	if _, err := repository.Worktree(); err != nil {
		return "", ErrNotRepository
	}
	return gitworker.WorktreeIdentity(mount, marker)
}

func (p Projects) checkGitDirectory(ctx context.Context, worktree string) error {
	marker, err := (library.Root{Path: worktree}).ReadBounded(ctx, ".git", 4096)
	if err != nil {
		return err
	}
	target, found := strings.CutPrefix(strings.TrimSpace(string(marker)), "gitdir:")
	target = strings.TrimSpace(target)
	if !found || target == "" {
		return ErrNotRepository
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(worktree, target)
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return ErrMissing
	}
	if _, err := p.resolveMountedFolder(ctx, "", target); err == nil {
		return nil
	}
	// A linked worktree outside the common repository points back to its own
	// marker. A one-way redirect to an unrelated external repository is refused.
	link, err := (library.Root{Path: target}).ReadBounded(ctx, "gitdir", 4096)
	if err != nil {
		return ErrPermission
	}
	backlink := strings.TrimSpace(string(link))
	if !filepath.IsAbs(backlink) {
		backlink = filepath.Join(target, backlink)
	}
	backlink, err = filepath.EvalSymlinks(backlink)
	if err != nil || backlink != filepath.Join(worktree, ".git") {
		return ErrPermission
	}
	return nil
}

func (p Projects) read(ctx context.Context) (registry, int64, error) {
	state := registry{Version: 1, Repositories: []Repository{}}
	if err := p.ready(ctx); err != nil {
		return state, 0, err
	}
	body, revision, err := p.Session.Catalog.ReadPluginDocument(ctx, storageID, p.registryDocument())
	if err != nil {
		return state, 0, err
	}
	if revision == 0 {
		return state, 0, nil
	}
	if err := json.Unmarshal(body, &state); err != nil || state.Repositories == nil {
		return registry{}, 0, ErrStorage
	}
	if state.Version != 1 {
		return registry{}, 0, ErrVersionConflict
	}
	return state, revision, nil
}

func (p Projects) update(ctx context.Context, edit func(*registry) (bool, error)) error {
	for range 8 {
		state, revision, err := p.read(ctx)
		if err != nil {
			return err
		}
		changed, err := edit(&state)
		if err != nil || !changed {
			return err
		}
		body, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if err := p.ready(ctx); err != nil {
			return err
		}
		err = p.Session.Catalog.WritePluginDocument(ctx, storageID, p.registryDocument(), revision, body)
		if !errors.Is(err, library.ErrPluginDocumentConflict) {
			return err
		}
	}
	return ErrVersionConflict
}

func (p Projects) Register(ctx context.Context, rootID, input string, expected Candidate) (Repository, error) {
	candidate, err := p.confirmRegistration(ctx, rootID, input, expected)
	if err != nil {
		return Repository{}, err
	}
	values, _, err := p.saveRegistrations(ctx, []Candidate{candidate})
	return values[0], err
}

func (p Projects) confirmRegistration(ctx context.Context, rootID, input string, expected Candidate) (Candidate, error) {
	if err := p.ready(ctx); err != nil {
		return Candidate{}, err
	}
	if expected.Generation != p.Generation || expected.WorkspaceGeneration != p.Session.Generation {
		return Candidate{}, sdk.GitStaleOwner
	}
	candidate, err := p.Inspect(ctx, rootID, input)
	if err != nil {
		return Candidate{}, err
	}
	if candidate.Identity != expected.Identity || candidate.RootID != expected.RootID ||
		candidate.RelativePath != expected.RelativePath {
		return Candidate{}, ErrVersionConflict
	}
	return candidate, nil
}

type RegistrationBatch struct {
	Registered int `json:"registered"`
	Added      int `json:"added"`
}

func (p Projects) RegisterMany(ctx context.Context, expected []Candidate) (RegistrationBatch, error) {
	if len(expected) == 0 {
		return RegistrationBatch{}, ErrInvalidPath
	}
	ctx, done, err := p.workspaceWork(ctx)
	if err != nil {
		return RegistrationBatch{}, err
	}
	defer done()
	seen := make(map[string]bool, len(expected))
	candidates := make([]Candidate, 0, len(expected))
	for _, item := range expected {
		if item.RootID == "" {
			return RegistrationBatch{}, ErrInvalidPath
		}
		candidate, err := p.confirmRegistration(ctx, item.RootID, item.RelativePath, item)
		if err != nil {
			return RegistrationBatch{}, err
		}
		if !seen[candidate.Identity] {
			seen[candidate.Identity] = true
			candidates = append(candidates, candidate)
		}
	}
	_, added, err := p.saveRegistrations(ctx, candidates)
	if err != nil {
		return RegistrationBatch{}, err
	}
	return RegistrationBatch{Registered: len(candidates), Added: added}, nil
}

func (p Projects) saveRegistrations(ctx context.Context, candidates []Candidate) ([]Repository, int, error) {
	registered := make([]Repository, len(candidates))
	var added int
	err := p.update(ctx, func(state *registry) (bool, error) {
		added = 0
		changed := false
		positions := make(map[string]int, len(state.Repositories))
		for index, repository := range state.Repositories {
			positions[repository.Identity] = index
		}
		for i, candidate := range candidates {
			next := Repository{RootID: candidate.RootID, RelativePath: candidate.RelativePath,
				Name: candidate.Name, Identity: candidate.Identity}
			if at, found := positions[candidate.Identity]; found {
				next.ID = state.Repositories[at].ID
				changed = changed || state.Repositories[at] != next
				state.Repositories[at] = next
			} else {
				next.ID = rand.Text()
				positions[candidate.Identity] = len(state.Repositories)
				state.Repositories = append(state.Repositories, next)
				changed = true
				added++
			}
			registered[i] = next
		}
		return changed, nil
	})
	return registered, added, err
}

func (p Projects) List(ctx context.Context) (List, error) {
	state, _, err := p.read(ctx)
	if err != nil {
		return List{}, err
	}
	result := List{Repositories: make([]Registered, 0, len(state.Repositories))}
	for _, repo := range state.Repositories {
		if err := ctx.Err(); err != nil {
			return List{}, err
		}
		resolved, err := p.resolve(ctx, repo)
		if err != nil {
			resolved = Registered{Repository: repo, Error: err.Error()}
		}
		result.Repositories = append(result.Repositories, resolved)
	}
	return result, nil
}

func (p Projects) Locate(ctx context.Context, id string) (Registered, error) {
	state, _, err := p.read(ctx)
	if err != nil {
		return Registered{}, err
	}
	at := findRepository(state.Repositories, id)
	if at < 0 {
		return Registered{}, ErrMissing
	}
	return p.resolve(ctx, state.Repositories[at])
}

func (p Projects) resolve(ctx context.Context, repo Repository) (Registered, error) {
	folder, err := p.resolveMountedFolder(ctx, repo.RootID, repo.RelativePath)
	if err != nil {
		return Registered{}, err
	}
	candidate, err := p.inspectWorktree(ctx, folder)
	if err != nil {
		return Registered{}, err
	}
	if candidate.Identity != repo.Identity {
		return Registered{}, ErrVersionConflict
	}
	return Registered{Repository: repo, RootPath: candidate.RootPath, Available: true}, nil
}

func (p Projects) Remove(ctx context.Context, id string) (bool, error) {
	var removed bool
	err := p.update(ctx, func(state *registry) (bool, error) {
		at := findRepository(state.Repositories, id)
		removed = at >= 0
		if !removed {
			return false, nil
		}
		state.Repositories = slices.Delete(state.Repositories, at, at+1)
		return true, nil
	})
	return removed, err
}

func (p Projects) Status(ctx context.Context, id, revision string) (sdk.RepositoryStatus, error) {
	var status sdk.RepositoryStatus
	err := p.call(ctx, id, "status", sdk.RepositoryRequest{Revision: revision}, &status)
	return status, err
}

func (p Projects) History(ctx context.Context, id, cursor string, pageSize *int, ref ...string) (sdk.History, error) {
	var history sdk.History
	request := sdk.RepositoryRequest{Cursor: cursor, Limit: pageSize}
	if len(ref) > 0 {
		request.Ref = ref[0]
	}
	if request.Ref != "" {
		provider, enabled := p.Providers.Find(ProviderID)
		if !enabled || provider.Generation != p.Generation || !slices.Contains(provider.Actions, sdk.GitBranchesAction) {
			return history, ErrProviderClosed
		}
	}
	err := p.call(ctx, id, "history", request, &history)
	return history, historyError(err)
}

func (p Projects) Branches(ctx context.Context, id, cursor string, pageSize *int) (sdk.GitBranches, error) {
	var branches sdk.GitBranches
	err := p.call(ctx, id, sdk.GitBranchesAction, sdk.RepositoryRequest{Cursor: cursor, Limit: pageSize}, &branches)
	return branches, historyError(err)
}

func historyError(err error) error {
	if err != nil {
		switch sdk.GitError(err.Error()) {
		case ErrVersionConflict, sdk.GitHistoryLimit, sdk.GitBranchMissing, ErrInvalidPath:
			return sdk.GitError(err.Error())
		}
	}
	return err
}

func (p Projects) Diff(ctx context.Context, id, revision, file string, staged bool) (sdk.Difference, error) {
	var diff sdk.Difference
	err := p.call(ctx, id, "diff", sdk.RepositoryRequest{Revision: revision, File: file, Staged: staged}, &diff)
	return diff, err
}

func (p Projects) call(ctx context.Context, id, action string, request sdk.RepositoryRequest, output any) error {
	return p.callWithPublication(ctx, id, action, request, output, false)
}

func (p Projects) callWithPublication(ctx context.Context, id, action string, request sdk.RepositoryRequest, output any, publishing bool) error {
	repo, err := p.Locate(ctx, id)
	if err != nil {
		return err
	}
	return p.callRepository(ctx, repo, action, request, output, publishing)
}

func (p Projects) owner() sdk.OwnerRef {
	return sdk.OwnerRef{ProviderID: ProviderID, Generation: p.Generation, Scope: p.Session.Scope()}
}
func findRepository(repositories []Repository, id string) int {
	return slices.IndexFunc(repositories, func(repo Repository) bool { return repo.ID == id })
}
