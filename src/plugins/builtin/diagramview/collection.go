package diagramview

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type CollectionQuery struct {
	RootID    string `json:"root_id,omitempty" jsonschema:"mounted root ID or empty for all roots"`
	Directory string `json:"directory,omitempty" jsonschema:"directory path relative to the root"`
	Query     string `json:"query,omitempty" jsonschema:"case-insensitive title or path substring"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"continuation token from the previous page"`
	Limit     int    `json:"limit,omitempty" jsonschema:"result limit from 1 to 100, defaults to 36"`
}

type CollectionPage struct {
	Items  []CollectionItem
	Cursor string
}

type CollectionItem struct {
	Entry      library.Entry
	Locator    documents.DiagramLocator
	Title      string
	Line       int
	MatchCount int
}

type collectionCursor struct {
	Key      string `json:"query"`
	Revision int64  `json:"revision"`
	Offset   int    `json:"offset"`
	Block    int    `json:"block"`
	Source   string `json:"source,omitempty"`
}

var ErrCollectionChanged = errors.New("the workspace index changed; start a new diagram query")

// QueryCollection projects catalog rows into folders, file rows, or individual search matches.
func QueryCollection(ctx context.Context, session *library.Session, kind string, query CollectionQuery) (CollectionPage, error) {
	return queryCollection(ctx, session, kind, query, strings.TrimSpace(query.Query) != "")
}

func queryCollection(ctx context.Context, session *library.Session, kind string, query CollectionQuery, blocks bool) (CollectionPage, error) {
	if session == nil || kind != "class" && kind != "mindmap" || len(query.Query) > 4096 ||
		len(query.Directory) > 4096 || len(query.Cursor) > 1024 || query.Limit < 0 || query.Limit > 100 {
		return CollectionPage{}, errors.New("invalid diagram query")
	}
	query.Directory = path.Clean(query.Directory)
	if strings.HasPrefix(query.Directory, "/") || query.Directory == ".." || strings.HasPrefix(query.Directory, "../") {
		return CollectionPage{}, errors.New("the diagram directory is outside the workspace")
	}
	query.Query = strings.ToLower(strings.TrimSpace(query.Query))
	if query.Limit == 0 {
		query.Limit = 36
	}
	roots := make(map[string]library.Root, len(session.Workspace.Roots))
	for _, root := range session.Workspace.Roots {
		roots[root.ID] = root
	}
	if query.RootID != "" {
		if _, ok := roots[query.RootID]; !ok {
			return CollectionPage{}, errors.New("the diagram root is outside the workspace")
		}
	}
	end, err := session.BeginWork()
	if err != nil {
		return CollectionPage{}, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.Context, cancel)
	defer cancel()
	defer stop()
	revision, err := session.Catalog.Revision(ctx)
	if err != nil {
		return CollectionPage{}, err
	}
	position, err := parseCollectionCursor(session.Scope(), kind, query, blocks, revision)
	if err != nil {
		return CollectionPage{}, err
	}
	page := CollectionPage{Items: make([]CollectionItem, 0, query.Limit)}
	if !blocks && query.RootID == "" {
		// The root picker presents mounts with their original display names.
		return page, nil
	}
	const candidateLimit, estimatedReadBudget = 36, 4 << 20
	rows, err := session.Catalog.List(ctx, library.Query{
		RootID: query.RootID, Directory: query.Directory, Descendants: blocks,
		Extensions: []string{".mmd", ".mermaid", ".md"}, KeepFolders: !blocks,
		Sort:  library.SortSpec{Field: library.SortName, FoldersFirst: true},
		Limit: candidateLimit + 1, Offset: position.Offset,
	})
	if err != nil {
		return CollectionPage{}, err
	}
	more := len(rows) > candidateLimit
	var estimatedRead int64
	for _, entry := range rows[:min(candidateLimit, len(rows))] {
		if err := ctx.Err(); err != nil {
			return CollectionPage{}, err
		}
		if !entry.Directory && estimatedRead != 0 && estimatedRead+entry.Size > estimatedReadBudget {
			more = true
			break
		}
		if entry.Directory {
			if len(page.Items) == query.Limit {
				more = true
				break
			}
			page.Items = append(page.Items, CollectionItem{Entry: entry, Title: entry.Name})
		} else if root, available := roots[entry.RootID]; available {
			estimatedRead += entry.Size
			source, err := documents.ReadDiagramSource(ctx, root, entry, kind, position.Source)
			if err != nil && position.Block != 0 {
				return CollectionPage{}, errors.Join(ErrCollectionChanged, err)
			}
			if err == nil && addCollectionMatches(&page, query, &position, entry, source, blocks) {
				more = true
				break
			}
		}
		position.Offset++
		position.Block, position.Source = 0, ""
	}
	latest, err := session.Catalog.Revision(ctx)
	if err != nil {
		return CollectionPage{}, err
	}
	if latest != revision {
		return CollectionPage{}, ErrCollectionChanged
	}
	if more {
		encoded, err := json.Marshal(position)
		if err != nil {
			return CollectionPage{}, err
		}
		page.Cursor = base64.RawURLEncoding.EncodeToString(encoded)
	}
	return page, nil
}

// addCollectionMatches reports whether the cursor needs to resume within this source.
func addCollectionMatches(page *CollectionPage, query CollectionQuery, position *collectionCursor, entry library.Entry,
	source documents.MarkdownDiagrams, blocks bool) bool {
	count := len(source.Blocks)
	if !blocks {
		count = min(count, 1)
	}
	pathMatches := strings.Contains(strings.ToLower(entry.Relative), query.Query)
	resourceID := strconv.FormatInt(entry.ID, 10)
	for index := position.Block; index < count; index++ {
		block := source.Blocks[index]
		if !pathMatches && !strings.Contains(strings.ToLower(block.Title), query.Query) {
			continue
		}
		if len(page.Items) == query.Limit {
			if index > 0 {
				position.Block, position.Source = index, source.Revision
			}
			return true
		}
		page.Items = append(page.Items, CollectionItem{
			Entry: entry, Title: block.Title, Line: block.Line, MatchCount: len(source.Blocks),
			Locator: documents.DiagramLocator{ResourceID: resourceID, BlockID: block.ID, FileRevision: source.Revision},
		})
	}
	return false
}

func parseCollectionCursor(scope, kind string, query CollectionQuery, blocks bool, revision int64) (collectionCursor, error) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q,%q,%q,%q,%q,%t", scope, kind, query.RootID, query.Directory, query.Query, blocks))))
	if query.Cursor == "" {
		return collectionCursor{Key: key, Revision: revision}, nil
	}
	var position collectionCursor
	data, err := base64.RawURLEncoding.DecodeString(query.Cursor)
	if err != nil || json.Unmarshal(data, &position) != nil || position.Offset < 0 || position.Block < 0 ||
		position.Key != key || position.Block > 0 && len(position.Source) != 64 || position.Block == 0 && position.Source != "" {
		return collectionCursor{}, errors.New("invalid diagram cursor")
	}
	if position.Revision != revision {
		return collectionCursor{}, ErrCollectionChanged
	}
	return position, nil
}
