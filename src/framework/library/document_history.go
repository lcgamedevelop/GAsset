package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type DocumentHistoryState string

const (
	DocumentAvailable   DocumentHistoryState = "available"
	DocumentMissing     DocumentHistoryState = "missing"
	DocumentUnavailable DocumentHistoryState = "unavailable"
)

const MaxDocumentHistoryLimit = 1000

type DocumentHistoryEntry struct {
	ID             int64                `json:"id"`
	RootID         string               `json:"root_id"`
	Path           string               `json:"path"`
	BlockID        string               `json:"block_id,omitempty"`
	Opened         time.Time            `json:"opened_at"`
	State          DocumentHistoryState `json:"state"`
	SourceRevision string               `json:"-"`
	mount          string
	indexedType    FileType
}

var ErrDocumentHistoryUnavailable = errors.New("the recent document is unavailable")

// RecordDocumentOpen admits a completed viewer open for asynchronous persistence.
// An admitted write drains with the session so that closing the window preserves it.
func (s *Session) RecordDocumentOpen(provider string, entry Entry, blockID, sourceRevision string, opened time.Time, complete func(error)) error {
	root, exists := s.documentHistoryRoot(entry.RootID)
	if !exists || provider == "" || entry.ID <= 0 || entry.Directory || entry.Symlink || entry.Ignored ||
		!validIgnorePath(entry.Relative) || !filepath.IsLocal(filepath.FromSlash(entry.Relative)) {
		return ErrDocumentHistoryUnavailable
	}
	end, err := s.BeginWork()
	if err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(s.Context), 5*time.Second)
		_, err := s.Catalog.db.Execute(ctx, `INSERT INTO document_open_history(provider, root, mount, path, block, source_revision, opened)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(provider, root, mount, path) DO UPDATE
			SET block = excluded.block, source_revision = excluded.source_revision, opened = excluded.opened
			WHERE excluded.opened >= document_open_history.opened`,
			provider, root.ID, root.Path, entry.Relative, blockID, sourceRevision, opened.UnixNano())
		cancel()
		end()
		complete(err)
	}()
	return nil
}

func (s *Session) RecentDocumentHistory(ctx context.Context, provider, kind string, limit int) ([]DocumentHistoryEntry, error) {
	if limit < 1 || limit > MaxDocumentHistoryLimit {
		return nil, errors.New("invalid document history limit")
	}
	end, err := s.BeginWork()
	if err != nil {
		return nil, err
	}
	defer end()
	rows, err := s.Catalog.documentHistory(ctx, "h.provider = ? ORDER BY h.opened DESC, h.id DESC LIMIT ?", provider, int64(limit))
	if err != nil {
		return nil, err
	}
	mounts := make(map[string]*os.Root)
	defer func() {
		for _, mount := range mounts {
			if mount != nil {
				_ = mount.Close()
			}
		}
	}()
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := &rows[i]
		root, ok := s.documentHistoryRoot(row.RootID)
		if !ok || root.Path != row.mount || !validIgnorePath(row.Path) || !filepath.IsLocal(filepath.FromSlash(row.Path)) {
			continue
		}
		mount, tried := mounts[row.RootID]
		if !tried {
			mount, _ = openPhysicalMount(root)
			mounts[row.RootID] = mount
		}
		if mount == nil {
			continue
		}
		_, err := regularMountFileInfo(mount, row.Path)
		switch {
		case err == nil && row.matchesType(provider, kind, row.indexedType):
			row.State = DocumentAvailable
		case errors.Is(err, fs.ErrNotExist):
			row.State = DocumentMissing
		}
	}
	return rows, ctx.Err()
}

func (s *Session) ResolveDocumentHistory(ctx context.Context, provider, kind string, id int64) (DocumentHistoryEntry, Entry, error) {
	end, err := s.BeginWork()
	if err != nil {
		return DocumentHistoryEntry{}, Entry{}, err
	}
	defer end()
	rows, err := s.Catalog.documentHistory(ctx, "h.provider = ? AND h.id = ?", provider, id)
	if err != nil {
		return DocumentHistoryEntry{}, Entry{}, err
	}
	if len(rows) == 0 {
		return DocumentHistoryEntry{}, Entry{}, ErrDocumentHistoryUnavailable
	}
	row := rows[0]
	root, ok := s.documentHistoryRoot(row.RootID)
	if !ok || root.Path != row.mount || !row.matchesType(provider, kind, row.indexedType) {
		return row, Entry{}, ErrDocumentHistoryUnavailable
	}
	file, err := root.OpenRegularFile(row.Path)
	if err != nil {
		return row, Entry{}, ErrDocumentHistoryUnavailable
	}
	defer file.Close()
	ignored, err := s.IsIgnored(ctx, row.RootID, row.Path, false)
	if err != nil {
		return row, Entry{}, err
	}
	if ignored {
		return row, Entry{}, ErrDocumentHistoryUnavailable
	}
	entry, err := s.Catalog.findEntry(ctx, "e.root = ? AND e.path = ? AND e.directory = 0", row.RootID, row.Path)
	if err != nil {
		return row, Entry{}, err
	}
	if !row.matchesType(provider, kind, entry.Type) {
		return row, Entry{}, ErrDocumentHistoryUnavailable
	}
	info, err := file.Stat()
	if err != nil {
		return row, Entry{}, err
	}
	entry.Size, entry.Modified = info.Size(), info.ModTime().UnixNano()
	return row, entry, ctx.Err()
}

func (c *Catalog) documentHistory(ctx context.Context, filter string, args ...any) ([]DocumentHistoryEntry, error) {
	rows, err := c.db.Query(ctx, `SELECT h.id, h.root, h.mount, h.path, h.block, h.source_revision, h.opened,
		COALESCE(e.provider, ''), COALESCE(e.type_id, '')
		FROM document_open_history h LEFT JOIN entries e ON e.root = h.root AND e.path = h.path AND e.directory = 0`+
		c.mountFilter("e.root")+" WHERE "+filter, args...)
	if err != nil {
		return nil, err
	}
	entries := make([]DocumentHistoryEntry, 0, len(rows.Values))
	for _, row := range rows.Values {
		entries = append(entries, DocumentHistoryEntry{
			ID: row[0].(int64), RootID: row[1].(string), mount: row[2].(string), Path: row[3].(string),
			BlockID: row[4].(string), SourceRevision: row[5].(string),
			Opened: time.Unix(0, row[6].(int64)).UTC(), State: DocumentUnavailable,
			indexedType: FileType{Provider: row[7].(string), ID: row[8].(string)},
		})
	}
	return entries, nil
}

func (row DocumentHistoryEntry) matchesType(provider, kind string, indexed FileType) bool {
	if indexed.Provider == "" {
		return false
	}
	if row.BlockID != "" && strings.EqualFold(filepath.Ext(row.Path), ".md") {
		return true
	}
	return indexed.Provider == provider && indexed.ID == kind
}

func (s *Session) documentHistoryRoot(id string) (Root, bool) {
	for _, root := range s.Workspace.Roots {
		if root.ID == id && root.Path != "" {
			return root, true
		}
	}
	return Root{}, false
}
