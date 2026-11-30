package library

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const MaxIgnoreRules = 256
const globalIgnoreFileName = "global-ignore-rules.json"

type GlobalIgnores struct {
	Revision         string   `json:"revision"`
	UseGitIgnore     bool     `json:"use_gitignore"`
	PlatformPatterns []string `json:"platformPatterns,omitempty"`
	Patterns         []string `json:"patterns"`
}

type IgnorePattern struct {
	RootID    string `json:"root_id,omitempty"`
	Directory string `json:"directory,omitempty"`
	Pattern   string `json:"pattern"`
}

type IgnorePath struct {
	RootID    string `json:"root_id"`
	Directory string `json:"directory,omitempty"`
	Path      string `json:"path"`
}

type WorkspaceIgnores struct {
	Revision string           `json:"revision"`
	Patterns []IgnorePattern  `json:"ignored_patterns"`
	Paths    []IgnorePath     `json:"ignored_paths"`
	Rules    []ProcessingRule `json:"rules"`
}

type ProcessingRule struct {
	RootID    string `json:"root_id"`
	Path      string `json:"path"`
	Extension string `json:"extension"`
	Recursive bool   `json:"recursive"`
	Enabled   bool   `json:"enabled"`
}

type GlobalIgnoreStore struct {
	mu   sync.Mutex
	file string
	data GlobalIgnores
}

func DefaultGlobalIgnores() GlobalIgnores {
	return GlobalIgnores{Revision: "0", UseGitIgnore: true, Patterns: []string{".git/", ".gasset/"}}
}

func platformIgnorePatterns() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{".DS_Store", "._*", ".AppleDouble/", ".LSOverride", ".Spotlight-V100/", ".Trashes/", ".fseventsd/", ".TemporaryItems/"}
	case "windows":
		return []string{"[Tt]humbs.db", "[Dd]esktop.ini", "[Ee]hthumbs.db", "$RECYCLE.BIN/", "System Volume Information/"}
	case "linux":
		return []string{".directory", ".Trash/", ".Trash-*/", ".nfs*"}
	default:
		return nil
	}
}

type globalIgnoreFile struct {
	Version int           `json:"version"`
	Rules   GlobalIgnores `json:"rules"`
}

func OpenGlobalIgnoreStore(stateDir string) (*GlobalIgnoreStore, error) {
	store := &GlobalIgnoreStore{file: filepath.Join(stateDir, globalIgnoreFileName), data: DefaultGlobalIgnores()}
	body, err := os.ReadFile(store.file)
	if errors.Is(err, fs.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	var saved globalIgnoreFile
	if err := json.Unmarshal(body, &saved); err != nil {
		return nil, err
	}
	if saved.Version != 1 {
		return nil, errors.New("unsupported ignore rules version")
	}
	if _, err := strconv.ParseUint(saved.Rules.Revision, 10, 63); err != nil || !validPatterns(saved.Rules.Patterns) {
		return nil, errors.New("invalid saved ignore rules")
	}
	store.data = saved.Rules
	return store, nil
}

func (s *GlobalIgnoreStore) Snapshot() GlobalIgnores {
	s.mu.Lock()
	defer s.mu.Unlock()
	value := s.data
	value.PlatformPatterns = platformIgnorePatterns()
	value.Patterns = append([]string{}, value.Patterns...)
	return value
}

func (s *GlobalIgnoreStore) Replace(ctx context.Context, next GlobalIgnores) error {
	if !validPatterns(next.Patterns) {
		return errors.New("invalid ignore pattern")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if next.Revision != NextIgnoreRevision(s.data.Revision) {
		return errors.New("ignore rules changed; reload before saving")
	}
	next.PlatformPatterns = nil
	next.Patterns = append([]string{}, next.Patterns...)
	if err := ReplaceFileContext(ctx, s.file, func(file *os.File) error {
		return json.NewEncoder(file).Encode(globalIgnoreFile{Version: 1, Rules: next})
	}); err != nil {
		return err
	}
	s.data = next
	return nil
}

func NextIgnoreRevision(revision string) string {
	number, _ := strconv.ParseUint(revision, 10, 63)
	return strconv.FormatUint(number+1, 10)
}

func validPatterns(patterns []string) bool {
	if len(patterns) > MaxIgnoreRules {
		return false
	}
	for _, pattern := range patterns {
		if !validIgnorePattern(pattern) {
			return false
		}
	}
	return true
}

func validIgnorePattern(pattern string) bool {
	return pattern != "" && len(pattern) <= 4096 && !strings.ContainsAny(pattern, "\x00\r\n")
}

func validateWorkspaceIgnores(workspace Workspace, rules WorkspaceIgnores) error {
	if len(rules.Patterns) > MaxIgnoreRules || len(rules.Paths) > MaxIgnoreRules {
		return errors.New("ignore rule limit exceeded")
	}
	roots := make(map[string]bool, len(workspace.Roots)+len(workspace.DetachedRoots))
	for _, root := range workspace.Roots {
		roots[root.ID] = true
	}
	for _, root := range workspace.DetachedRoots {
		roots[root.ID] = true
	}
	for _, rule := range rules.Patterns {
		if !validIgnorePattern(rule.Pattern) || rule.RootID != "" && !roots[rule.RootID] ||
			rule.Directory != "" && (rule.RootID == "" || !validIgnorePath(rule.Directory)) {
			return errors.New("invalid scoped ignore pattern")
		}
	}
	for _, rule := range rules.Paths {
		if !roots[rule.RootID] || !validIgnorePath(rule.Path) || rule.Directory != "" &&
			(!validIgnorePath(rule.Directory) || !strings.HasPrefix(rule.Path, rule.Directory+"/")) {
			return errors.New("invalid workspace-relative ignore path")
		}
	}
	if len(rules.Rules) > MaxIgnoreRules {
		return errors.New("resource processing rule limit exceeded")
	}
	for _, rule := range rules.Rules {
		if rule.RootID != "" && !validStoredID(rule.RootID) || rule.Path != "" && !validIgnorePath(rule.Path) ||
			len(rule.Extension) > 256 || rule.Extension != "" &&
			(!strings.HasPrefix(rule.Extension, ".") || strings.ContainsAny(rule.Extension, "/\\\x00")) {
			return errors.New("invalid resource processing rule")
		}
	}
	return nil
}

func validIgnorePath(value string) bool {
	return len(value) <= 16384 && value != "." && fs.ValidPath(value) &&
		!strings.ContainsAny(value, "\\\x00") && path.Clean(value) == value
}

const ignoresOwner = "gasset.framework"
const ignoresDocument = "ignore-rules"

func (s *Session) WorkspaceIgnores(ctx context.Context) (WorkspaceIgnores, error) {
	return readWorkspaceIgnores(ctx, s.Catalog)
}

func readWorkspaceIgnores(ctx context.Context, catalog *Catalog) (WorkspaceIgnores, error) {
	data, revision, err := catalog.ReadPluginDocument(ctx, ignoresOwner, ignoresDocument)
	if err != nil {
		return WorkspaceIgnores{}, err
	}
	value := WorkspaceIgnores{Revision: strconv.FormatInt(revision, 10), Patterns: []IgnorePattern{}, Paths: []IgnorePath{}}
	if len(data) != 0 {
		if err := json.Unmarshal(data, &value); err != nil {
			return WorkspaceIgnores{}, err
		}
	}
	value.Revision = strconv.FormatInt(revision, 10)
	return value, nil
}

// ProcessingGeneration identifies the current workspace policy within this session.
func (s *Session) ProcessingGeneration() uint64 {
	return s.ignoreRevision.Load()
}

// CheckProcessing admits derived work and captures the workspace policy generation.
func (s *Session) CheckProcessing(ctx context.Context, entry Entry) (uint64, error) {
	if err := s.Context.Err(); err != nil {
		return 0, err
	}
	if entry.Ignored {
		return 0, errors.New("resource processing is disabled for this file")
	}
	s.Catalog.stateMu.RLock()
	defer s.Catalog.stateMu.RUnlock()
	policy, err := s.WorkspaceIgnores(ctx)
	if err != nil {
		return 0, err
	}
	if !policy.allowsProcessing(entry.RootID, entry.Relative) {
		return 0, errors.New("resource processing is disabled for this file")
	}
	return s.ProcessingGeneration(), nil
}

func (p WorkspaceIgnores) allowsProcessing(rootID, relative string) bool {
	allowed := true
	extension := path.Ext(relative)
	for _, rule := range p.Rules {
		if (rule.RootID == "" || rule.RootID == rootID) &&
			(rule.Extension == "" || strings.EqualFold(rule.Extension, extension)) &&
			(rule.Path == "" || rule.Path == relative || rule.Recursive && strings.HasPrefix(relative, rule.Path+"/")) {
			allowed = rule.Enabled
		}
	}
	return allowed
}

func (s *Session) ReplaceWorkspaceIgnores(ctx context.Context, next WorkspaceIgnores) error {
	if err := validateWorkspaceIgnores(s.Workspace, next); err != nil {
		return err
	}
	revision, err := strconv.ParseInt(next.Revision, 10, 64)
	if err != nil || revision <= 0 {
		return errors.New("invalid ignore rules revision")
	}
	s.Catalog.stateMu.Lock()
	if next.Rules == nil {
		current, err := s.WorkspaceIgnores(ctx)
		if err != nil {
			s.Catalog.stateMu.Unlock()
			return err
		}
		next.Rules = current.Rules
	}
	data, err := workspaceIgnoreBody(next)
	if err == nil {
		err = s.Catalog.WritePluginDocument(ctx, ignoresOwner, ignoresDocument, revision-1, data)
	}
	if err == nil {
		s.ignoreRevision.Add(1)
	}
	s.Catalog.stateMu.Unlock()
	if err != nil {
		return err
	}
	s.Refresh()
	return nil
}

func workspaceIgnoreBody(next WorkspaceIgnores) ([]byte, error) {
	// Exact paths are set-like while pattern order is significant.
	next.Paths = slices.Clone(next.Paths)
	seen := make(map[IgnorePath]bool, len(next.Paths))
	next.Paths = slices.DeleteFunc(next.Paths, func(rule IgnorePath) bool {
		duplicate := seen[rule]
		seen[rule] = true
		return duplicate
	})
	return json.Marshal(next)
}

func (s *Session) IsIgnored(ctx context.Context, rootID, relative string, directory bool) (bool, error) {
	if relative != "" && !validIgnorePath(relative) {
		return false, errors.New("invalid workspace-relative ignore path")
	}
	for _, root := range s.Workspace.Roots {
		if root.ID != rootID {
			continue
		}
		if relative == "" {
			return false, nil
		}
		workspace, err := s.WorkspaceIgnores(ctx)
		if err != nil {
			return false, err
		}
		mount, err := os.OpenRoot(root.Path)
		if err != nil {
			return false, err
		}
		defer mount.Close()
		global := DefaultGlobalIgnores()
		if s.globalIgnores != nil {
			global = s.globalIgnores()
		}
		ignore := newIgnoreScan(mount, root.ID, global, workspace)
		return ignore.ignoredAncestor(path.Dir(relative)) != "" || ignore.entryIgnored(relative, directory), nil
	}
	return false, errors.New("root is outside the granted workspace")
}
