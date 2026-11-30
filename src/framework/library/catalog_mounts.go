package library

import (
	"context"

	"github.com/egoist/mygo/plugins/sqlite"
)

const visibleCatalogRoots = `SELECT m.root FROM mounted_roots AS m
	JOIN catalog_mount_paths AS p ON p.root=m.root AND p.path=m.path`

// configureMounts keeps dormant rows available for later rebinding and hides
// them from this session. A changed path becomes visible after its first scan.
func (c *Catalog) configureMounts(ctx context.Context, roots []Root) error {
	statements := []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS catalog_mount_paths (root TEXT PRIMARY KEY, path TEXT NOT NULL)`},
		{SQL: `CREATE TEMP TABLE mounted_roots (root TEXT PRIMARY KEY, path TEXT NOT NULL)`},
	}
	for _, root := range roots {
		statements = append(statements,
			sqlite.Statement{SQL: `INSERT INTO mounted_roots VALUES (?,?)`, Args: []any{root.ID, root.Path}},
			sqlite.Statement{SQL: `INSERT OR IGNORE INTO catalog_mount_paths VALUES (?,?)`, Args: []any{root.ID, root.Path}})
	}
	if _, err := c.db.Transaction(ctx, statements); err != nil {
		return err
	}
	c.scoped = true
	return nil
}

func (c *Catalog) mountFilter(column string) string {
	if c.scoped {
		return ` AND ` + column + ` IN (` + visibleCatalogRoots + `)`
	}
	return ""
}

func (c *Catalog) rootInScope(ctx context.Context, rootID string) (bool, error) {
	if !c.scoped {
		return true, nil
	}
	rows, err := c.db.Query(ctx, `SELECT 1 FROM (`+visibleCatalogRoots+`) WHERE root=?`, rootID)
	return len(rows.Values) == 1, err
}
