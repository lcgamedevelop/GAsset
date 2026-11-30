package library

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Page struct {
	Entries    []Entry
	Cursor     string
	Revision   int64
	Complete   bool
	Diagnostic string
}

type cursorPosition struct {
	Revision int64  `json:"revision"`
	Query    string `json:"query"`
	Offset   int    `json:"offset"`
}

// ErrAssetCursorExpired reports that a continuation no longer matches its query or revision.
var ErrAssetCursorExpired = errors.New("asset cursor expired; start a new query")

func (c *Catalog) Revision(ctx context.Context) (int64, error) {
	rows, err := c.db.Query(ctx, "SELECT revision FROM catalog_state WHERE id = 1")
	if err != nil {
		return 0, err
	}
	return rows.Values[0][0].(int64), nil
}

func (c *Catalog) ListPage(ctx context.Context, query Query, cursor string) (Page, error) {
	query.Sort = query.Sort.Normalized()
	if err := query.Sort.Validate(); err != nil {
		return Page{}, err
	}
	limit := query.Limit
	if limit < 1 || limit > 256 {
		limit = 100
	}
	query.Limit, query.Offset = 0, 0
	raw, err := json.Marshal(query)
	if err != nil {
		return Page{}, err
	}
	hash := sha256.Sum256(raw)
	key := fmt.Sprintf("%x", hash)
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	revision, err := c.Revision(ctx)
	if err != nil {
		return Page{}, err
	}
	if cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(data) > 1024 {
			return Page{}, errors.New("invalid asset cursor")
		}
		var position cursorPosition
		if err := json.Unmarshal(data, &position); err != nil || position.Offset < 0 ||
			position.Revision != revision || position.Query != key {
			return Page{}, ErrAssetCursorExpired
		}
		query.Offset = position.Offset
	}
	query.Limit = limit + 1
	entries, err := c.List(ctx, query)
	if err != nil {
		return Page{}, err
	}
	result := Page{Entries: entries[:min(limit, len(entries))], Revision: revision}
	result.Complete, err = c.queryComplete(ctx, query)
	if err != nil {
		return Page{}, err
	}
	if !result.Complete {
		result.Diagnostic = "Index coverage is incomplete; refresh the affected scope"
	}
	if len(entries) > limit {
		data, _ := json.Marshal(cursorPosition{Revision: revision, Query: key, Offset: query.Offset + limit})
		result.Cursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return result, nil
}

func (c *Catalog) queryComplete(ctx context.Context, query Query) (bool, error) {
	roots := query.Roots
	directory := "."
	if query.RootID != "" {
		roots = []string{query.RootID}
		if query.Directory != "" {
			directory = query.Directory
		}
	}
	if len(roots) == 0 {
		rows, err := c.db.Query(ctx, "SELECT root FROM folder_summaries WHERE path='.'"+c.mountFilter("root"))
		if err != nil {
			return false, err
		}
		for _, row := range rows.Values {
			roots = append(roots, row[0].(string))
		}
	}
	if len(roots) == 0 {
		return false, nil
	}
	for _, root := range roots {
		if available, err := c.rootInScope(ctx, root); !available || err != nil {
			return false, err
		}
		rows, err := c.db.Query(ctx, "SELECT state FROM folder_summaries WHERE root=? AND path=?", root, directory)
		if err != nil {
			return false, err
		}
		if len(rows.Values) != 1 || rows.Values[0][0].(string) != string(FolderReady) {
			return false, nil
		}
		failures, err := c.db.Query(ctx, "SELECT path FROM scan_failures WHERE root=?", root)
		if err != nil {
			return false, err
		}
		for _, row := range failures.Values {
			failed := row[0].(string)
			if failed == "." || directory == "." || failed == directory || strings.HasPrefix(failed, directory+"/") || strings.HasPrefix(directory, failed+"/") {
				return false, nil
			}
		}
	}
	return true, nil
}
