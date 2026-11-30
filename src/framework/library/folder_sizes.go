package library

import (
	"context"
	"path"

	"github.com/egoist/mygo/plugins/sqlite"
)

type FolderState string

const (
	FolderReady       FolderState = "ready"
	FolderPending     FolderState = "pending"
	FolderPartial     FolderState = "partial"
	FolderUnavailable FolderState = "unavailable"
)

type FolderSummary struct {
	State   FolderState `json:"state"`
	Bytes   int64       `json:"bytes"`
	Files   int64       `json:"files"`
	Folders int64       `json:"folders"`
}

func (c *Catalog) markUnavailable(ctx context.Context, rootID, directory string) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	statements := []sqlite.Statement{{
		SQL:  "INSERT OR IGNORE INTO scan_failures(root,path) VALUES(?,?)",
		Args: []any{rootID, directory},
	}, {
		SQL: `INSERT INTO folder_summaries(root,path,bytes,files,folders,state) VALUES(?,?,0,0,0,'unavailable')
			ON CONFLICT(root,path) DO UPDATE SET state='unavailable'`,
		Args: []any{rootID, directory},
	}, {
		SQL:  "UPDATE folder_summaries SET state='unavailable' WHERE root=? AND (?='.' OR substr(path,1,length(?)+1)=?||'/')",
		Args: []any{rootID, directory, directory, directory},
	}}
	for ancestor := directory; ancestor != "."; {
		ancestor = path.Dir(ancestor)
		statements = append(statements, sqlite.Statement{
			SQL:  "UPDATE folder_summaries SET state='partial' WHERE root=? AND path=?",
			Args: []any{rootID, ancestor},
		})
	}
	statements = append(statements, sqlite.Statement{SQL: "UPDATE catalog_state SET revision=revision+1 WHERE id=1"})
	_, err := c.db.Transaction(ctx, statements)
	return err
}

func summaryStatement(root, directory string) sqlite.Statement {
	return sqlite.Statement{
		SQL: `INSERT INTO folder_summaries(root, path, bytes, files, folders, state)
			SELECT ?, ?, COALESCE(SUM(CASE WHEN e.directory = 0 THEN e.size ELSE f.bytes END), 0),
				COALESCE(SUM(CASE WHEN e.directory = 0 THEN 1 ELSE f.files END), 0),
				COALESCE(SUM(CASE WHEN e.directory = 0 THEN 0 ELSE f.folders + 1 END), 0),
				CASE WHEN SUM(CASE WHEN e.directory = 1 AND COALESCE(f.state, 'pending') <> 'ready' THEN 1 ELSE 0 END) > 0
					THEN 'partial' ELSE 'ready' END
			FROM entries e LEFT JOIN folder_summaries f ON f.root = e.root AND f.path = e.path
			WHERE e.root = ? AND e.parent = ?
			ON CONFLICT(root,path) DO UPDATE SET bytes=excluded.bytes, files=excluded.files,
				folders=excluded.folders, state=excluded.state`,
		Args: []any{root, directory, root, directory},
	}
}

func (c *Catalog) Invalidate(ctx context.Context, rootID, directory string) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	statements := []sqlite.Statement{{
		SQL:  "UPDATE folder_summaries SET state = 'pending' WHERE root = ? AND (path = ? OR ? = '.' OR substr(path, 1, length(?) + 1) = ? || '/')",
		Args: []any{rootID, directory, directory, directory, directory},
	}}
	for ancestor := directory; ancestor != "."; {
		ancestor = path.Dir(ancestor)
		statements = append(statements, sqlite.Statement{
			SQL:  "UPDATE folder_summaries SET state = 'pending' WHERE root = ? AND path = ?",
			Args: []any{rootID, ancestor},
		})
	}
	statements = append(statements, sqlite.Statement{SQL: "UPDATE catalog_state SET revision = revision + 1 WHERE id = 1"})
	_, err := c.db.Transaction(ctx, statements)
	if err == nil {
		c.generations[rootID]++
	}
	return err
}
