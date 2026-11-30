package library

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
)

// MountedPathKey identifies a relative path in one workspace mount.
type MountedPathKey struct {
	RootID   string
	Relative string
}

func (p MountedPathKey) Parent() MountedPathKey {
	return MountedPathKey{RootID: p.RootID, Relative: path.Dir(p.Relative)}
}

func (p MountedPathKey) Within(scope MountedPathKey) bool {
	return p.RootID == scope.RootID &&
		(scope.Relative == "." || p.Relative == scope.Relative || strings.HasPrefix(p.Relative, scope.Relative+"/"))
}

type CatalogFields uint8

const (
	CatalogSize CatalogFields = 1 << iota
	CatalogModified
	CatalogMembership
	CatalogMetadata
)

type CatalogPathChange struct {
	Path   MountedPathKey
	Fields CatalogFields
}

// CatalogChangeBatch describes committed catalog changes and live directory hints.
// Subscribers treat its slices as read-only and enqueue without blocking a scan.
type CatalogChangeBatch struct {
	Generation     string
	Revision       int64
	Paths          []CatalogPathChange
	LiveScopes     []MountedPathKey
	FailedScopes   []MountedPathKey
	RecoveryScopes []MountedPathKey
}

const catalogChangeLimit = 512

func (b CatalogChangeBatch) Empty() bool {
	return len(b.Paths)+len(b.LiveScopes)+len(b.FailedScopes)+len(b.RecoveryScopes) == 0
}

// Merge retains the scopes of both batches, including changes preceding the latest revision.
func (b *CatalogChangeBatch) Merge(next CatalogChangeBatch) {
	b.Generation = next.Generation
	b.Revision = max(b.Revision, next.Revision)
	b.Paths = append(b.Paths, next.Paths...)
	b.LiveScopes = append(b.LiveScopes, next.LiveScopes...)
	b.FailedScopes = append(b.FailedScopes, next.FailedScopes...)
	b.RecoveryScopes = append(b.RecoveryScopes, next.RecoveryScopes...)
	if len(b.Paths)+len(b.LiveScopes)+len(b.FailedScopes)+len(b.RecoveryScopes) <= catalogChangeLimit {
		return
	}
	var roots []MountedPathKey
	add := func(key MountedPathKey) {
		root := MountedPathKey{RootID: key.RootID, Relative: "."}
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	for _, change := range b.Paths {
		add(change.Path)
	}
	for _, scopes := range [][]MountedPathKey{b.LiveScopes, b.FailedScopes, b.RecoveryScopes} {
		for _, scope := range scopes {
			add(scope)
		}
	}
	b.Paths, b.LiveScopes, b.FailedScopes, b.RecoveryScopes = nil, nil, nil, roots
}

type catalogChangeSubscription struct {
	changed func(CatalogChangeBatch)
}

func (s *Session) SubscribeCatalogChanges(changed func(CatalogChangeBatch)) (stop func(), err error) {
	if changed == nil {
		return nil, errors.New("catalog change callback is required")
	}
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	if err := s.Context.Err(); err != nil {
		return nil, err
	}
	subscription := &catalogChangeSubscription{changed: changed}
	if s.catalogChanges == nil {
		s.catalogChanges = make(map[*catalogChangeSubscription]struct{})
	}
	s.catalogChanges[subscription] = struct{}{}
	return func() {
		s.sourceMu.Lock()
		delete(s.catalogChanges, subscription)
		s.sourceMu.Unlock()
	}, nil
}

func (s *Session) tracksCatalogChanges() bool {
	s.sourceMu.Lock()
	defer s.sourceMu.Unlock()
	return len(s.catalogChanges) > 0
}

func (s *Session) publishCatalogChanges(batch CatalogChangeBatch) {
	if batch.Empty() {
		return
	}
	s.sourceMu.Lock()
	callbacks := make([]func(CatalogChangeBatch), 0, len(s.catalogChanges))
	for subscription := range s.catalogChanges {
		callbacks = append(callbacks, subscription.changed)
	}
	s.sourceMu.Unlock()
	batch.Generation = s.Generation
	for _, changed := range callbacks {
		if s.Context.Err() != nil {
			break
		}
		changed(batch)
	}
}

func scanChangeStatements(root, directory string, remove sqlite.Statement) []sqlite.Statement {
	return []sqlite.Statement{
		{SQL: "DELETE FROM scan_tree_changes"},
		{SQL: "DELETE FROM scan_tree_summaries"},
		{SQL: `INSERT INTO scan_tree_summaries SELECT path, bytes, files, folders FROM folder_summaries
			WHERE root = ? AND (? = '.' OR path = '.' OR path = ? OR substr(path, 1, length(?) + 1) = ? || '/'
			OR substr(?, 1, length(path) + 1) = path || '/')`,
			Args: []any{root, directory, directory, directory, directory, directory}},
		{SQL: `INSERT INTO scan_tree_changes
			SELECT path, fields FROM (
				SELECT s.path, CASE WHEN e.id IS NULL OR s.parent <> e.parent OR s.name <> e.name
					OR s.directory <> e.directory OR s.type_id <> e.type_id OR s.provider <> e.provider THEN ?
					ELSE (CASE WHEN s.size <> e.size THEN ? ELSE 0 END)
						| (CASE WHEN s.modified <> e.modified THEN ? ELSE 0 END)
						| (CASE WHEN s.type_label <> e.type_label THEN ? ELSE 0 END) END AS fields
				FROM scan_entries s LEFT JOIN entries e ON e.root = s.root AND e.path = s.path
			) WHERE fields <> 0`,
			Args: []any{int(CatalogMembership), int(CatalogSize), int(CatalogModified), int(CatalogMetadata)}},
		{SQL: `INSERT OR IGNORE INTO scan_tree_changes SELECT e.path, ? FROM entries e WHERE ` +
			strings.TrimPrefix(remove.SQL, "DELETE FROM entries WHERE ") +
			` AND NOT EXISTS (SELECT 1 FROM scan_entries s WHERE s.root = e.root AND s.path = e.path)`,
			Args: append([]any{int(CatalogMembership)}, remove.Args...)},
	}
}

func scanSummaryChanges(root string) sqlite.Statement {
	return sqlite.Statement{SQL: `INSERT INTO scan_tree_changes
		SELECT f.path, CASE WHEN f.bytes <> before.bytes THEN ? ELSE ? END
		FROM folder_summaries f JOIN scan_tree_summaries before ON before.path = f.path
		WHERE f.root = ? AND f.path <> '.' AND
			(f.bytes <> before.bytes OR f.files <> before.files OR f.folders <> before.folders)
		ON CONFLICT(path) DO UPDATE SET fields = fields | excluded.fields`,
		Args: []any{int(CatalogSize), int(CatalogMetadata), root}}
}

func (c *Catalog) scanFailurePaths(ctx context.Context, scope MountedPathKey) ([]string, error) {
	rows, err := c.db.Query(ctx, `SELECT path FROM scan_failures WHERE root = ? AND
		(? = '.' OR path = ? OR substr(path, 1, length(?) + 1) = ? || '/') LIMIT ?`,
		scope.RootID, scope.Relative, scope.Relative, scope.Relative, scope.Relative, catalogChangeLimit+1)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(rows.Values))
	for _, row := range rows.Values {
		paths = append(paths, row[0].(string))
	}
	return paths, nil
}

func (c *Catalog) readPublishedChanges(ctx context.Context, scope MountedPathKey,
	priorFailures []string, coverageUnknown bool, batch *CatalogChangeBatch) {
	batch.Revision, _ = c.Revision(ctx)
	rows, err := c.db.Query(ctx, "SELECT path, fields FROM scan_tree_changes LIMIT ?", catalogChangeLimit+1)
	if err != nil || len(rows.Values) > catalogChangeLimit || coverageUnknown {
		batch.RecoveryScopes = append(batch.RecoveryScopes, scope)
		return
	}
	for _, row := range rows.Values {
		batch.Paths = append(batch.Paths, CatalogPathChange{
			Path:   MountedPathKey{RootID: scope.RootID, Relative: row[0].(string)},
			Fields: CatalogFields(row[1].(int64)),
		})
	}
	failures, err := c.scanFailurePaths(ctx, scope)
	if err != nil || len(failures) > catalogChangeLimit || len(priorFailures) > catalogChangeLimit {
		batch.RecoveryScopes = append(batch.RecoveryScopes, scope)
		return
	}
	for _, failure := range failures {
		if !slices.Contains(priorFailures, failure) {
			batch.FailedScopes = append(batch.FailedScopes, MountedPathKey{RootID: scope.RootID, Relative: failure})
		}
	}
	for _, failure := range priorFailures {
		if !slices.Contains(failures, failure) {
			batch.RecoveryScopes = append(batch.RecoveryScopes, MountedPathKey{RootID: scope.RootID, Relative: failure})
		}
	}
}
