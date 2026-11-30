package artboard

import (
	"context"
	"errors"
	"io/fs"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const (
	defaultCanvasLimit = 40
	defaultBrowseLimit = 36
	maxCanvasLimit     = 64
)

type CanvasListInput struct {
	RootID    string `json:"root_id,omitempty" jsonschema:"mounted root ID, or omitted for all roots"`
	Directory string `json:"directory,omitempty" jsonschema:"directory path relative to the root"`
	Query     string `json:"query,omitempty" jsonschema:"case-insensitive path substring"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"continuation token returned by the previous page"`
	Limit     int    `json:"limit,omitempty" jsonschema:"result count from 1 to 64, defaults to 40"`
}

type CanvasItem struct {
	ResourceID string `json:"resource_id"`
	RootID     string `json:"root_id"`
	Path       string `json:"path"`
}

type CanvasPage struct {
	Items  []CanvasItem `json:"items"`
	Cursor string       `json:"cursor"`
}

// ListCanvases shares the indexed UI Preview inventory between the desktop picker and MCP.
func ListCanvases(ctx context.Context, session *library.Session, input CanvasListInput) (CanvasPage, error) {
	if len(input.Query) > 1024 {
		return CanvasPage{}, errors.New("invalid UI Preview canvas query")
	}
	rows, err := listCanvasEntries(ctx, session, input, false)
	if err != nil {
		return CanvasPage{}, err
	}
	page := CanvasPage{Items: make([]CanvasItem, 0, len(rows.Entries)), Cursor: rows.Cursor}
	for _, entry := range rows.Entries {
		page.Items = append(page.Items, CanvasItem{
			ResourceID: strconv.FormatInt(entry.ID, 10), RootID: entry.RootID, Path: entry.Relative,
		})
	}
	return page, nil
}

type CollectionPage struct {
	Entries  []library.Entry
	Cursor   string
	Complete bool
}

// QueryCollection lists a folder's immediate contents or searches canvas paths below it.
func QueryCollection(ctx context.Context, session *library.Session, input CanvasListInput) (CollectionPage, error) {
	if len(input.Query) > 4096 || len(input.Directory) > 4096 ||
		session == nil || input.Limit < 0 || input.Limit > maxCanvasLimit {
		return CollectionPage{}, errors.New("invalid UI Preview directory query")
	}
	browse := strings.TrimSpace(input.Query) == ""
	if browse && input.RootID == "" {
		if input.Directory != "" && input.Directory != "." || input.Cursor != "" {
			return CollectionPage{}, errors.New("the UI Preview directory requires a mounted root")
		}
		return CollectionPage{Entries: []library.Entry{}, Complete: true}, nil
	}
	if browse && input.Limit == 0 {
		input.Limit = defaultBrowseLimit
	}
	rows, err := listCanvasEntries(ctx, session, input, browse)
	if err != nil {
		return CollectionPage{}, err
	}
	return CollectionPage{Entries: rows.Entries, Cursor: rows.Cursor, Complete: rows.Complete}, nil
}

func listCanvasEntries(ctx context.Context, session *library.Session, input CanvasListInput, browse bool) (library.Page, error) {
	if session == nil || len(input.Cursor) > 8192 ||
		input.Limit < 0 || input.Limit > maxCanvasLimit {
		return library.Page{}, errors.New("invalid UI Preview canvas query")
	}
	if input.Directory == "." {
		input.Directory = ""
	}
	if input.Directory != "" && (!fs.ValidPath(input.Directory) || strings.ContainsAny(input.Directory, "\\\x00")) {
		return library.Page{}, errors.New("the UI Preview directory is outside the workspace")
	}
	if input.RootID != "" {
		found := false
		for _, root := range session.Workspace.Roots {
			if root.ID == input.RootID {
				found = true
				break
			}
		}
		if !found {
			return library.Page{}, errors.New("the UI Preview root is outside the workspace")
		}
	}
	if input.Limit == 0 {
		input.Limit = defaultCanvasLimit
	}
	end, err := session.BeginWork()
	if err != nil {
		return library.Page{}, err
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(session.Context, cancel)
	defer stop()

	return session.Catalog.ListPage(ctx, library.Query{
		Scope: session.Scope(), RootID: input.RootID, Directory: input.Directory,
		KeepFolders: browse, Descendants: !browse, Search: strings.TrimSpace(input.Query), SearchPath: true,
		Types: []string{"artboard"}, Provider: "artboards", Extensions: []string{sourceExtension},
		OrderByPath: !browse, HideDotfiles: browse, MatchExtensionCase: browse, Limit: input.Limit,
	}, input.Cursor)
}
