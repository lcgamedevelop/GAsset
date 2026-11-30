package library

import (
	"context"
	"errors"
)

var ErrPluginDocumentConflict = errors.New("plugin document changed")

// ReadPluginDocument reads a document owned by a plugin in this workspace.
// An unwritten document returns an empty body and revision zero.
func (c *Catalog) ReadPluginDocument(ctx context.Context, plugin, name string) ([]byte, int64, error) {
	rows, err := c.db.Query(ctx, "SELECT body, revision FROM plugin_documents WHERE plugin = ? AND name = ?", plugin, name)
	if err != nil || len(rows.Values) == 0 {
		return nil, 0, err
	}
	return rows.Values[0][0].([]byte), rows.Values[0][1].(int64), nil
}

// WritePluginDocument publishes a document only if its last read revision matches.
func (c *Catalog) WritePluginDocument(ctx context.Context, plugin, name string, revision int64, body []byte) error {
	const insert = "INSERT OR IGNORE INTO plugin_documents (plugin, name, revision, body) VALUES (?, ?, 1, ?)"
	const update = "UPDATE plugin_documents SET revision = revision + 1, body = ? WHERE plugin = ? AND name = ? AND revision = ?"
	var changed int64
	if revision == 0 {
		result, err := c.db.Execute(ctx, insert, plugin, name, body)
		if err != nil {
			return err
		}
		changed = result.Changes
	} else {
		result, err := c.db.Execute(ctx, update, body, plugin, name, revision)
		if err != nil {
			return err
		}
		changed = result.Changes
	}
	if changed != 1 {
		return ErrPluginDocumentConflict
	}
	return nil
}
