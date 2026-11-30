package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

type FileType struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Provider string `json:"provider"`
}

type Entry struct {
	ID        int64          `json:"id"`
	RootID    string         `json:"rootId"`
	Relative  string         `json:"path"`
	Name      string         `json:"name"`
	Directory bool           `json:"directory"`
	Ignored   bool           `json:"ignored"`
	Symlink   bool           `json:"symlink"`
	Hidden    bool           `json:"hidden,omitempty"`
	Type      FileType       `json:"type"`
	Size      int64          `json:"size"`
	Modified  int64          `json:"modified"`
	Folder    *FolderSummary `json:"folder,omitempty"`
}

type Reference struct {
	ID        int64
	Name      string
	Directory bool
	Ignored   bool
	Symlink   bool
	Size      int64
}

func (entry Entry) Reference() Reference {
	return Reference{ID: entry.ID, Name: entry.Name, Directory: entry.Directory, Ignored: entry.Ignored, Symlink: entry.Symlink, Size: entry.Size}
}

const entryColumns = "e.id, e.root, e.path, e.name, e.directory, e.type_id, e.type_label, e.provider, e.size, e.modified, COALESCE(f.state, 'pending'), COALESCE(f.bytes, 0), COALESCE(f.files, 0), COALESCE(f.folders, 0)"

const entrySource = " FROM entries e LEFT JOIN folder_summaries f ON f.root = e.root AND f.path = e.path"

type Query struct {
	Scope              string
	RootID             string
	Roots              []string
	Directory          string
	Search             string
	SearchPath         bool `json:",omitempty"`
	Types              []string
	Extensions         []string `json:",omitempty"`
	MatchExtensionCase bool     `json:",omitempty"`
	Provider           string
	Sort               SortSpec
	OrderByPath        bool `json:",omitempty"`
	Limit              int
	Offset             int
	Hidden             bool `json:",omitempty"`
	HideDotfiles       bool `json:",omitempty"`
	DirectoriesOnly    bool `json:",omitempty"`
	KeepFolders        bool `json:",omitempty"`
	Descendants        bool `json:",omitempty"`
}

type Classifier func(path string) FileType

var errScanSuperseded = errors.New("scan superseded by a source change")

type Catalog struct {
	db          *sqlite.DB
	scoped      bool
	scanMu      sync.Mutex
	stateMu     sync.RWMutex
	generations map[string]uint64
}

const catalogSchema = `CREATE TABLE IF NOT EXISTS entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT, root TEXT NOT NULL, parent TEXT NOT NULL, path TEXT NOT NULL,
	name TEXT NOT NULL, directory INTEGER NOT NULL, type_id TEXT NOT NULL, type_label TEXT NOT NULL,
	provider TEXT NOT NULL, size INTEGER NOT NULL, modified INTEGER NOT NULL, scan INTEGER NOT NULL,
	UNIQUE (root, path)
)`

const scanColumns = "root, parent, path, name, directory, type_id, type_label, provider, size, modified, scan"

const publishScan = `INSERT INTO entries (` + scanColumns + `)
	SELECT ` + scanColumns + ` FROM scan_entries WHERE true
	ON CONFLICT(root, path) DO UPDATE SET parent=excluded.parent, name=excluded.name,
	directory=excluded.directory, type_id=excluded.type_id, type_label=excluded.type_label,
	provider=excluded.provider, size=excluded.size, modified=excluded.modified, scan=excluded.scan`

func OpenCatalog(ctx context.Context, path string) (*Catalog, error) {
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	statements := []sqlite.Statement{
		{SQL: catalogSchema},
		{SQL: `CREATE INDEX IF NOT EXISTS entries_folder ON entries(root, parent, directory DESC, name COLLATE NOCASE, id)`},
		{SQL: `CREATE INDEX IF NOT EXISTS entries_type ON entries(type_id, name COLLATE NOCASE, id)`},
		{SQL: `CREATE TEMP TABLE scan_entries AS SELECT ` + scanColumns + ` FROM entries WHERE false`},
		{SQL: `CREATE INDEX scan_entries_by_path ON scan_entries(root, path)`},
		{SQL: `CREATE TEMP TABLE scan_tree_changes (path TEXT PRIMARY KEY, fields INTEGER NOT NULL)`},
		{SQL: `CREATE TEMP TABLE scan_tree_summaries (path TEXT PRIMARY KEY, bytes INTEGER, files INTEGER, folders INTEGER)`},
		{SQL: `CREATE TABLE IF NOT EXISTS folder_summaries (
			root TEXT NOT NULL, path TEXT NOT NULL, bytes INTEGER NOT NULL, files INTEGER NOT NULL,
			folders INTEGER NOT NULL, state TEXT NOT NULL, PRIMARY KEY(root, path))`},
		{SQL: `CREATE TEMP TABLE scan_summaries AS SELECT * FROM folder_summaries WHERE false`},
		{SQL: `CREATE TABLE IF NOT EXISTS scan_failures(root TEXT NOT NULL,path TEXT NOT NULL,PRIMARY KEY(root,path))`},
		{SQL: `CREATE TABLE IF NOT EXISTS catalog_state (id INTEGER PRIMARY KEY, revision INTEGER NOT NULL)`},
		{SQL: `INSERT OR IGNORE INTO catalog_state VALUES (1, 0)`},
		{SQL: `CREATE TABLE IF NOT EXISTS plugin_documents (
			plugin TEXT NOT NULL, name TEXT NOT NULL, revision INTEGER NOT NULL,
			body BLOB NOT NULL, PRIMARY KEY(plugin, name))`},
		{SQL: `CREATE TABLE IF NOT EXISTS document_open_history (
			id INTEGER PRIMARY KEY, provider TEXT NOT NULL, root TEXT NOT NULL, mount TEXT NOT NULL,
			path TEXT NOT NULL, block TEXT NOT NULL, source_revision TEXT NOT NULL, opened INTEGER NOT NULL,
			UNIQUE(provider, root, mount, path))`},
		{SQL: `CREATE INDEX IF NOT EXISTS recent_document_opens ON document_open_history(provider, opened DESC, id DESC)`},
	}
	if _, err := db.Transaction(ctx, statements); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Catalog{db: db, generations: make(map[string]uint64)}, nil
}

func (c *Catalog) Close() error { return c.db.Close() }

func (c *Catalog) Scan(ctx context.Context, root Root, directory string, classify Classifier) (scanErr error) {
	return c.scanWithIgnores(ctx, root, directory, classify, DefaultGlobalIgnores(), WorkspaceIgnores{}, nil)
}

func (c *Catalog) scanWithIgnores(ctx context.Context, root Root, directory string, classify Classifier,
	global GlobalIgnores, workspace WorkspaceIgnores, policyCurrent func() bool) error {
	return c.scan(ctx, root, directory, classify, global, workspace, policyCurrent, nil)
}

func (c *Catalog) scan(ctx context.Context, root Root, directory string, classify Classifier,
	global GlobalIgnores, workspace WorkspaceIgnores, policyCurrent func() bool, changes *CatalogChangeBatch) (scanErr error) {
	c.scanMu.Lock()
	defer c.scanMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	c.stateMu.RLock()
	generation := c.generations[root.ID]
	c.stateMu.RUnlock()
	if !filepath.IsLocal(filepath.FromSlash(directory)) {
		return errors.New("scan directory is outside the workspace")
	}
	defer func() {
		if scanErr != nil && !errors.Is(scanErr, errScanSuperseded) && ctx.Err() == nil {
			if err := c.markUnavailable(ctx, root.ID, directory); err == nil && changes != nil {
				changes.Revision, _ = c.Revision(ctx)
				changes.FailedScopes = append(changes.FailedScopes, MountedPathKey{RootID: root.ID, Relative: directory})
			}
		}
	}()
	scope, err := openPhysicalMount(root)
	if err != nil {
		return err
	}
	defer scope.Close()
	ignores := newIgnoreScan(scope, root.ID, global, workspace)
	for {
		err := verifyScanDirectory(scope, directory)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) || directory == "." {
			return err
		}
		directory = filepath.ToSlash(filepath.Dir(filepath.FromSlash(directory)))
	}
	if ancestor := ignores.ignoredAncestor(directory); ancestor != "" {
		directory = ancestor
	}
	if _, err := c.db.Execute(ctx, "DELETE FROM scan_entries"); err != nil {
		return err
	}
	if _, err := c.db.Execute(ctx, "DELETE FROM scan_summaries"); err != nil {
		return err
	}
	totals := map[string]*FolderSummary{}
	var folders []string
	var unreadable []string
	ensure := func(relative string) *FolderSummary {
		if totals[relative] == nil {
			totals[relative] = &FolderSummary{State: FolderReady}
			folders = append(folders, relative)
		}
		return totals[relative]
	}
	ensure(directory)
	token := time.Now().UnixNano()
	batch := make([]sqlite.Statement, 0, 256)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := c.db.Transaction(ctx, batch)
		batch = batch[:0]
		return err
	}
	err = fs.WalkDir(scope.FS(), directory, func(relative string, item fs.DirEntry, err error) error {
		path := filepath.Join(root.Path, filepath.FromSlash(relative))
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if relative != directory && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if relative == directory {
				return err
			}
			relative = filepath.ToSlash(relative)
			unreadable = append(unreadable, relative)
			if item != nil && item.IsDir() {
				ensure(relative).State = FolderPartial
			} else {
				ensure(filepath.ToSlash(filepath.Dir(relative))).State = FolderPartial
			}
			return nil
		}
		if item.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if relative == "." {
			return nil
		}
		if ignores.entryIgnored(relative, item.IsDir()) {
			if item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := item.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			unreadable = append(unreadable, filepath.ToSlash(relative))
			ensure(filepath.ToSlash(filepath.Dir(relative))).State = FolderPartial
			return nil
		}
		size := info.Size()
		if item.IsDir() {
			size = 0
			ensure(filepath.ToSlash(relative))
		} else if item.Type().IsRegular() {
			parent := ensure(filepath.ToSlash(filepath.Dir(relative)))
			parent.Bytes += size
			parent.Files++
		} else {
			return nil
		}
		kind := FileType{ID: "folder", Label: "Folder", Provider: "Files"}
		if !item.IsDir() {
			kind = UnregisteredType(path)
			if classify != nil && item.Type().IsRegular() {
				kind = classify(path)
			}
		}
		batch = append(batch, sqlite.Statement{
			SQL: "INSERT INTO scan_entries (" + scanColumns + ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			Args: []any{
				root.ID, filepath.ToSlash(filepath.Dir(relative)), filepath.ToSlash(relative),
				item.Name(), item.IsDir(), kind.ID, kind.Label, kind.Provider, size,
				info.ModTime().UnixNano(), token,
			}})
		if len(batch) == cap(batch) {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	for index := len(folders) - 1; index >= 0; index-- {
		folder := folders[index]
		value := totals[folder]
		batch = append(batch, sqlite.Statement{
			SQL:  "INSERT INTO scan_summaries (root, path, bytes, files, folders, state) VALUES (?, ?, ?, ?, ?, ?)",
			Args: []any{root.ID, folder, value.Bytes, value.Files, value.Folders, string(value.State)},
		})
		if folder != directory {
			parent := totals[filepath.ToSlash(filepath.Dir(filepath.FromSlash(folder)))]
			if parent != nil {
				parent.Bytes += value.Bytes
				parent.Files += value.Files
				parent.Folders += value.Folders + 1
				if value.State != FolderReady {
					parent.State = FolderPartial
				}
			}
		}
		if len(batch) == cap(batch) {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	remove := sqlite.Statement{SQL: "DELETE FROM entries WHERE root = ? AND scan <> ?", Args: []any{root.ID, token}}
	if directory != "." {
		remove.SQL += " AND (path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
		remove.Args = append(remove.Args, directory, directory, directory)
	}
	removeSummaries := sqlite.Statement{SQL: "DELETE FROM folder_summaries WHERE root = ?", Args: []any{root.ID}}
	if directory != "." {
		removeSummaries.SQL += " AND (path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
		removeSummaries.Args = append(removeSummaries.Args, directory, directory, directory)
	}
	reusePrevious := true
	if directory == "." {
		var err error
		reusePrevious, err = c.rootInScope(ctx, root.ID)
		if err != nil {
			return err
		}
	}
	for _, prefix := range unreadable {
		if !reusePrevious {
			break
		}
		excluded := " AND NOT (path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
		remove.SQL += excluded
		remove.Args = append(remove.Args, prefix, prefix, prefix)
		removeSummaries.SQL += excluded
		removeSummaries.Args = append(removeSummaries.Args, prefix, prefix, prefix)
	}
	statements := []sqlite.Statement{{SQL: publishScan}, remove, removeSummaries,
		{SQL: `INSERT INTO folder_summaries SELECT * FROM scan_summaries WHERE true
			ON CONFLICT(root,path) DO UPDATE SET bytes=excluded.bytes, files=excluded.files,
				folders=excluded.folders, state=excluded.state`}}
	clearFailures := sqlite.Statement{SQL: "DELETE FROM scan_failures WHERE root=?", Args: []any{root.ID}}
	if directory != "." {
		clearFailures.SQL += " AND (path=? OR substr(path,1,length(?)+1)=?||'/')"
		clearFailures.Args = append(clearFailures.Args, directory, directory, directory)
	}
	statements = append(statements, clearFailures)
	for _, prefix := range unreadable {
		statements = append(statements, sqlite.Statement{SQL: "INSERT OR IGNORE INTO scan_failures(root,path) VALUES(?,?)", Args: []any{root.ID, prefix}})
		statements = append(statements, sqlite.Statement{
			SQL:  "UPDATE folder_summaries SET state = 'partial' WHERE root = ? AND (path = ? OR substr(path, 1, length(?) + 1) = ? || '/')",
			Args: []any{root.ID, prefix, prefix, prefix},
		})
	}
	for ancestor := directory; ancestor != "."; {
		ancestor = filepath.ToSlash(filepath.Dir(filepath.FromSlash(ancestor)))
		statements = append(statements, summaryStatement(root.ID, ancestor))
	}
	statements = append(statements, sqlite.Statement{
		SQL: `UPDATE folder_summaries SET state='partial' WHERE root=? AND state='ready'
			AND EXISTS(SELECT 1 FROM scan_failures f WHERE f.root=folder_summaries.root AND
			(f.path='.' OR folder_summaries.path='.' OR f.path=folder_summaries.path OR
			substr(f.path,1,length(folder_summaries.path)+1)=folder_summaries.path||'/' OR
			substr(folder_summaries.path,1,length(f.path)+1)=f.path||'/'))`,
		Args: []any{root.ID},
	})
	if c.scoped && directory == "." && !reusePrevious {
		statements = append(statements, sqlite.Statement{
			SQL: `UPDATE catalog_mount_paths SET path=? WHERE root=?`, Args: []any{root.Path, root.ID},
		})
	}
	statements = append(statements, sqlite.Statement{SQL: "UPDATE catalog_state SET revision = revision + 1 WHERE id = 1"})
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.generations[root.ID] != generation || policyCurrent != nil && !policyCurrent() {
		return errScanSuperseded
	}
	scopeKey := MountedPathKey{RootID: root.ID, Relative: directory}
	var priorFailures []string
	var failureReadErr error
	if changes != nil {
		priorFailures, failureReadErr = c.scanFailurePaths(ctx, scopeKey)
		statements = append(scanChangeStatements(root.ID, directory, remove), statements...)
		statements = append(statements, scanSummaryChanges(root.ID))
	}
	_, err = c.db.Transaction(ctx, statements)
	if err == nil && changes != nil {
		c.readPublishedChanges(ctx, scopeKey, priorFailures, failureReadErr != nil, changes)
	}
	return err
}

func verifyScanDirectory(root *os.Root, relative string) error {
	current := "."
	for _, component := range strings.Split(relative, "/") {
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("scan directory contains a symbolic link or junction")
		}
		if !info.IsDir() {
			return fs.ErrNotExist
		}
	}
	return nil
}

func UnregisteredType(path string) FileType {
	suffix := strings.ToLower(filepath.Ext(path))
	label := suffix
	if label == "" {
		label = "No extension"
	}
	return FileType{ID: "extension:" + suffix, Label: label, Provider: "Unregistered"}
}

func (c *Catalog) listFilter(q Query) (string, []any) {
	filter := " WHERE 1 = 1" + c.mountFilter("e.root")
	var args []any
	if len(q.Roots) > 0 {
		filter += " AND e.root IN (?" + strings.Repeat(",?", len(q.Roots)-1) + ")"
		for _, root := range q.Roots {
			args = append(args, root)
		}
	}
	if q.HideDotfiles {
		filter += " AND substr(e.name,1,1) <> '.'"
		if q.RootID == "" {
			filter += " AND substr(e.path,1,1) <> '.' AND instr(e.path, '/.') = 0"
		}
	}
	if q.DirectoriesOnly {
		filter += " AND e.directory = 1"
	}
	if q.Provider != "" {
		if q.KeepFolders {
			filter += " AND (e.directory = 1 OR e.provider = ?)"
		} else {
			filter += " AND e.provider = ?"
		}
		args = append(args, q.Provider)
	}
	if q.RootID != "" {
		filter += " AND e.root = ?"
		args = append(args, q.RootID)
	}
	if q.Descendants {
		if q.Directory != "" && q.Directory != "." {
			filter += " AND e.path >= ? AND e.path < ?"
			args = append(args, q.Directory+"/", q.Directory+"0")
		}
	} else if q.RootID != "" {
		filter += " AND e.parent = ?"
		directory := q.Directory
		if directory == "" {
			directory = "."
		}
		args = append(args, directory)
	}
	if text := strings.TrimSpace(q.Search); text != "" {
		column := "e.name"
		if q.SearchPath {
			column = "e.path"
		}
		filter += " AND instr(lower(" + column + "), lower(?)) > 0"
		args = append(args, text)
	}
	if len(q.Types) > 0 {
		filter += " AND ("
		if q.KeepFolders {
			filter += "e.directory = 1 OR "
		}
		filter += "e.type_id IN (?" + strings.Repeat(", ?", len(q.Types)-1) + "))"
		for _, kind := range q.Types {
			args = append(args, kind)
		}
	}
	if len(q.Extensions) > 0 {
		filter += " AND ("
		if q.KeepFolders {
			filter += "e.directory = 1 OR "
		}
		filter += "(e.directory = 0 AND ("
		column := "lower(substr(e.name, -length(?)))"
		if q.MatchExtensionCase {
			column = "substr(e.name, -length(?))"
		}
		for index, extension := range q.Extensions {
			if index > 0 {
				filter += " OR "
			}
			if extension == "" {
				filter += "instr(e.name, '.') = 0"
				continue
			}
			filter += column + " = ?"
			if !q.MatchExtensionCase {
				extension = strings.ToLower(extension)
			}
			args = append(args, extension, extension)
		}
		filter += ")))"
	}
	return filter, args
}

func (c *Catalog) listStatement(q Query, fields string) (string, []any) {
	spec := q.Sort.Normalized()
	filter, args := c.listFilter(q)
	column := "e.name COLLATE NOCASE"
	switch spec.Field {
	case SortType:
		column = "e.type_id COLLATE NOCASE"
	case SortSize:
		column = "CASE WHEN e.directory = 0 THEN e.size WHEN f.state = 'ready' THEN f.bytes ELSE NULL END"
	case SortModified:
		column = "e.modified"
	}
	order := " ASC"
	if spec.Descending {
		order = " DESC"
	}
	group := ""
	if spec.FoldersFirst {
		group = "e.directory DESC, "
	}
	if spec.Field == SortSize {
		group += "CASE WHEN e.directory = 1 AND COALESCE(f.state, 'pending') <> 'ready' THEN 1 ELSE 0 END, "
	}
	sortOrder := group + column + order + ", e.name COLLATE NOCASE, e.id"
	if q.OrderByPath {
		sortOrder = "e.path COLLATE NOCASE, e.root, e.id"
	}
	statement := "SELECT " + fields + entrySource + filter + " ORDER BY " + sortOrder
	if q.Limit > 0 {
		statement += " LIMIT ?"
		args = append(args, q.Limit)
		if q.Offset > 0 {
			statement += " OFFSET ?"
			args = append(args, q.Offset)
		}
	}
	return statement, args
}

// DirectoryTotals counts all indexed children, including nonignored dot entries.
// Browse search, type selection, and pagination have no effect on these totals.
func (c *Catalog) DirectoryTotals(ctx context.Context, root, directory string) (BrowseTotals, error) {
	filter, args := c.listFilter(Query{RootID: root, Directory: directory})
	rows, err := c.db.Query(ctx, `SELECT COALESCE(SUM(e.directory = 0), 0),
		COALESCE(SUM(e.directory = 1), 0),
		COALESCE(SUM(CASE WHEN e.directory = 0 THEN e.size ELSE 0 END), 0) FROM entries e`+filter, args...)
	if err != nil {
		return BrowseTotals{}, err
	}
	row := rows.Values[0]
	return BrowseTotals{Files: row[0].(int64), Folders: row[1].(int64), Bytes: row[2].(int64)}, nil
}

func (c *Catalog) countMatches(ctx context.Context, q Query) (int64, error) {
	filter, args := c.listFilter(q)
	rows, err := c.db.Query(ctx, "SELECT COUNT(*) FROM entries e"+filter, args...)
	if err != nil {
		return 0, err
	}
	return rows.Values[0][0].(int64), nil
}

func (c *Catalog) List(ctx context.Context, q Query) ([]Entry, error) {
	if err := q.Sort.Normalized().Validate(); err != nil {
		return nil, err
	}
	query, args := c.listStatement(q, entryColumns)
	rows, err := c.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return unpack(rows), nil
}

func (c *Catalog) Ordered(ctx context.Context, q Query) ([]Reference, error) {
	if err := q.Sort.Normalized().Validate(); err != nil {
		return nil, err
	}
	query, args := c.listStatement(q, "e.id, e.name, e.directory, e.size")
	rows, err := c.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	references := make([]Reference, 0, len(rows.Values))
	for _, row := range rows.Values {
		references = append(references, Reference{
			ID: row[0].(int64), Name: row[1].(string), Directory: row[2].(int64) != 0, Size: row[3].(int64),
		})
	}
	return references, nil
}

func (c *Catalog) Read(ctx context.Context, references []Reference) ([]Entry, error) {
	if len(references) == 0 {
		return nil, nil
	}
	query := "SELECT " + entryColumns + entrySource + " WHERE e.id IN (?" +
		strings.Repeat(", ?", len(references)-1) + ")" + c.mountFilter("e.root")
	values := make([]any, len(references))
	for index, reference := range references {
		values[index] = reference.ID
	}
	rows, err := c.db.Query(ctx, query, values...)
	if err != nil {
		return nil, err
	}
	return unpack(rows), nil
}

func unpack(rows sqlite.Rows) []Entry {
	entries := make([]Entry, 0, len(rows.Values))
	for _, row := range rows.Values {
		entry := Entry{
			ID: row[0].(int64), RootID: row[1].(string), Relative: row[2].(string),
			Name: row[3].(string), Directory: row[4].(int64) != 0,
			Type: FileType{ID: row[5].(string), Label: row[6].(string), Provider: row[7].(string)},
			Size: row[8].(int64), Modified: row[9].(int64),
		}
		entry.Hidden = strings.HasPrefix(entry.Name, ".")
		if entry.Directory {
			entry.Folder = &FolderSummary{
				State: FolderState(row[10].(string)), Bytes: row[11].(int64),
				Files: row[12].(int64), Folders: row[13].(int64),
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

func (c *Catalog) Find(ctx context.Context, id int64) (Entry, error) {
	return c.findEntry(ctx, "e.id = ?", id)
}

func (c *Catalog) findEntry(ctx context.Context, condition string, values ...any) (Entry, error) {
	rows, err := c.db.Query(ctx, "SELECT "+entryColumns+entrySource+" WHERE "+condition+c.mountFilter("e.root"), values...)
	if err != nil {
		return Entry{}, err
	}
	entries := unpack(rows)
	if len(entries) == 0 {
		return Entry{}, errors.New("asset is no longer indexed")
	}
	return entries[0], nil
}

func CatalogPath(stateDir string, workspace Workspace) (string, error) {
	if !ValidName(workspace.ID) {
		return "", fmt.Errorf("invalid workspace ID %q", workspace.ID)
	}
	directory := filepath.Join(stateDir, "catalogs")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(directory, workspace.ID+".sqlite"), nil
}
