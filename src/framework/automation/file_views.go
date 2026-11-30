package automation

import (
	"context"
	"errors"
	"path"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fileViewHistoryLimit = 32

type fileViewScope struct {
	session        *library.Session
	stateDirectory string
}

type FileViewUpdate struct {
	ID        string                    `json:"view_session_id"`
	Revision  uint64                    `json:"revision"`
	Location  *library.FileViewLocation `json:"location,omitempty"`
	Filters   *library.FileViewFilters  `json:"filters,omitempty"`
	History   string                    `json:"history,omitempty" jsonschema:"back or forward"`
	Selection *library.FileViewAssetRef `json:"selection,omitempty" jsonschema:"asset reference; an empty object or zero asset ID clears selection"`
	Preview   *library.FileViewAssetRef `json:"preview,omitempty" jsonschema:"regular file reference; an empty object or zero asset ID clears preview"`
	Reveal    *library.FileViewAssetRef `json:"reveal,omitempty" jsonschema:"navigate to this asset's parent and select it"`
}

type FileViewBrowse struct {
	ID     string `json:"view_session_id"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type FileViewPage struct {
	Revision uint64                `json:"view_revision"`
	Entries  []ListedAsset         `json:"entries"`
	More     bool                  `json:"more"`
	Totals   *library.BrowseTotals `json:"totals,omitempty"`
	Matched  *int64                `json:"matched,omitempty"`
}

func registerFileViewTools(server *mcp.Server, views *library.ViewSessions, scope fileViewScope) {
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.files.update", Description: "Set a logical Files folder, filters, selection, or preview. Navigate back or forward, or reveal an indexed asset."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request FileViewUpdate) (*mcp.CallToolResult, library.LogicalView, error) {
			view, err := scope.update(ctx, views, request)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.files.browse", Description: "Browse one page using a logical Files view's mounted folder and filters."},
		func(ctx context.Context, _ *mcp.CallToolRequest, request FileViewBrowse) (*mcp.CallToolResult, FileViewPage, error) {
			page, err := scope.browse(ctx, views, request)
			return nil, page, err
		})
}

func (scope fileViewScope) permits(root, relative string) bool {
	if scope.stateDirectory != "" {
		return permitsRemotePath(scope.session.Workspace, scope.stateDirectory, root, relative)
	}
	return hasRoot(scope.session.Workspace, root) && library.ValidTransferPath(relative)
}

func (scope fileViewScope) folder(ctx context.Context, location library.FileViewLocation, hidden bool) error {
	if !scope.permits(location.RootID, location.Directory) || hidden && scope.stateDirectory != "" {
		return errors.New("permission_denied")
	}
	directory := location.Directory
	if directory == "" {
		directory = "."
	}
	_, err := scope.session.ResolveBrowseFolder(ctx, location.RootID, directory, hidden)
	return err
}

func (scope fileViewScope) asset(ctx context.Context, reference library.FileViewAssetRef) (library.Entry, error) {
	if reference.ID <= 0 || reference.Revision == "" {
		return library.Entry{}, errors.New("an indexed asset ID and revision are required")
	}
	entry, err := scope.session.Catalog.Find(ctx, reference.ID)
	if err != nil {
		return library.Entry{}, err
	}
	if reference.Revision != revisionOf(entry) {
		return library.Entry{}, errors.New("stale_handle")
	}
	if !scope.permits(entry.RootID, entry.Relative) || entry.Symlink ||
		scope.stateDirectory != "" && !permitsRemoteMutation(scope.session.Workspace, scope.stateDirectory, entry) {
		return library.Entry{}, errors.New("permission_denied")
	}
	return entry, nil
}

func fileViewAsset(entry library.Entry) library.FileViewAsset {
	return library.FileViewAsset{
		FileViewAssetRef: library.FileViewAssetRef{ID: entry.ID, Revision: revisionOf(entry)},
		RootID:           entry.RootID, Path: entry.Relative, Name: entry.Name, Directory: entry.Directory, Type: entry.Type, Size: entry.Size,
	}
}

func fileViewParent(entry library.Entry) library.FileViewLocation {
	folder := path.Dir(entry.Relative)
	if folder == "." {
		folder = ""
	}
	return library.FileViewLocation{RootID: entry.RootID, Directory: folder}
}

func fileViewQuery(filters library.FileViewFilters) (library.Query, error) {
	if len(filters.Search) > 4096 || len(filters.Types) > 128 {
		return library.Query{}, errors.New("invalid Files view filters")
	}
	query := library.Query{Search: filters.Search, Hidden: filters.Hidden, Types: filters.Types,
		Sort: library.DefaultSort(), KeepFolders: true}
	if filters.Sort != nil {
		if err := filters.Sort.Validate(); err != nil {
			return library.Query{}, err
		}
		query.Sort = *filters.Sort
	}
	if err := query.SetExtensionFilters(filters.Extensions); err != nil {
		return library.Query{}, err
	}
	return query, nil
}

func (scope fileViewScope) update(ctx context.Context, views *library.ViewSessions, request FileViewUpdate) (library.LogicalView, error) {
	view, err := views.Read(request.ID)
	if err != nil {
		return library.LogicalView{}, err
	}
	if view.Revision != request.Revision {
		return library.LogicalView{}, library.ErrViewRevision
	}
	files := library.FileViewState{}
	if view.Files != nil {
		files = *view.Files
	}
	if request.Filters != nil {
		if _, err := fileViewQuery(*request.Filters); err != nil {
			return library.LogicalView{}, err
		}
		if request.Filters.Hidden && scope.stateDirectory != "" {
			return library.LogicalView{}, errors.New("permission_denied")
		}
		files.Filters = *request.Filters
		files.Selection, files.Preview = nil, nil
	}
	if err := scope.navigate(ctx, &files, request); err != nil {
		return library.LogicalView{}, err
	}
	if request.Filters != nil && files.Location != nil {
		if err := scope.folder(ctx, *files.Location, files.Filters.Hidden); err != nil {
			return library.LogicalView{}, err
		}
	}
	if request.Selection != nil {
		files.Selection, err = scope.pick(ctx, files, *request.Selection, false)
		if err != nil {
			return library.LogicalView{}, err
		}
	}
	if request.Preview != nil {
		files.Preview, err = scope.pick(ctx, files, *request.Preview, true)
		if err != nil {
			return library.LogicalView{}, err
		}
	}
	return views.SaveFiles(request.ID, request.Revision, files)
}

func (scope fileViewScope) navigate(ctx context.Context, files *library.FileViewState, request FileViewUpdate) error {
	if request.History != "" && (request.Location != nil || request.Reveal != nil) ||
		request.Reveal != nil && (request.Location != nil || request.Selection != nil) {
		return errors.New("provide one navigation action at a time")
	}
	if request.History != "" {
		index := files.HistoryIndex
		switch request.History {
		case "back":
			index--
		case "forward":
			index++
		default:
			return errors.New("select back or forward")
		}
		if index < 0 || index >= len(files.History) {
			return errors.New("the Files view has no location in that direction")
		}
		folder := files.History[index]
		if err := scope.folder(ctx, folder, files.Filters.Hidden); err != nil {
			return err
		}
		files.Location, files.HistoryIndex = &folder, index
		files.Selection, files.Preview = nil, nil
		return nil
	}
	location := request.Location
	var revealed *library.FileViewAsset
	if request.Reveal != nil {
		entry, err := scope.asset(ctx, *request.Reveal)
		if err != nil {
			return err
		}
		if _, err := scope.session.CaptureIndexedImportSource(ctx, entry); err != nil {
			return err
		}
		folder, asset := fileViewParent(entry), fileViewAsset(entry)
		location, revealed = &folder, &asset
	}
	if location == nil {
		return nil
	}
	if err := scope.folder(ctx, *location, files.Filters.Hidden); err != nil {
		return err
	}
	if files.Location == nil || *files.Location != *location {
		if files.Location != nil {
			files.History = files.History[:files.HistoryIndex+1]
		}
		files.History = append(files.History, *location)
		if len(files.History) > fileViewHistoryLimit {
			files.History = files.History[len(files.History)-fileViewHistoryLimit:]
		}
		files.Location, files.HistoryIndex = location, len(files.History)-1
		files.Selection, files.Preview = nil, nil
	}
	if revealed != nil {
		files.Filters.Search, files.Filters.Types, files.Filters.Extensions = "", nil, nil
		files.Selection, files.Preview = revealed, nil
	}
	return nil
}

func (scope fileViewScope) pick(ctx context.Context, files library.FileViewState, ref library.FileViewAssetRef, preview bool) (*library.FileViewAsset, error) {
	if ref.ID == 0 && ref.Revision == "" {
		return nil, nil
	}
	entry, err := scope.asset(ctx, ref)
	if err != nil {
		return nil, err
	}
	if files.Location == nil || *files.Location != fileViewParent(entry) || preview && entry.Directory {
		return nil, errors.New("select an asset in this Files location, or reveal it first")
	}
	if _, err := scope.session.CaptureIndexedImportSource(ctx, entry); err != nil {
		return nil, err
	}
	asset := fileViewAsset(entry)
	return &asset, nil
}

func (scope fileViewScope) browse(ctx context.Context, views *library.ViewSessions, request FileViewBrowse) (FileViewPage, error) {
	view, err := views.Read(request.ID)
	if err != nil {
		return FileViewPage{}, err
	}
	if view.Files == nil || view.Files.Location == nil {
		return FileViewPage{}, errors.New("choose a mounted Files location first")
	}
	if request.Offset < 0 || request.Limit < 0 || request.Limit > 100 {
		return FileViewPage{}, errors.New("invalid Files view page")
	}
	limit := request.Limit
	if limit == 0 {
		limit = 100
	}
	folder, filters := *view.Files.Location, view.Files.Filters
	if err := scope.folder(ctx, folder, filters.Hidden); err != nil {
		return FileViewPage{}, err
	}
	query, err := fileViewQuery(filters)
	if err != nil {
		return FileViewPage{}, err
	}
	query.RootID, query.Directory = folder.RootID, folder.Directory
	query.Offset, query.Limit = request.Offset, limit+1
	result := FileViewPage{Revision: view.Revision, Entries: make([]ListedAsset, 0, limit)}
	var rows []library.Entry
	if scope.stateDirectory == "" {
		page, err := scope.session.BrowsePage(ctx, query)
		if err != nil {
			return FileViewPage{}, err
		}
		rows, result.Totals, result.Matched = page.Entries, &page.Totals, &page.Matched
	} else {
		query.HideDotfiles = true
		rows, err = scope.session.Catalog.List(ctx, query)
		if err != nil {
			return FileViewPage{}, err
		}
	}
	result.More = len(rows) > limit
	for _, row := range rows[:min(len(rows), limit)] {
		if scope.permits(row.RootID, row.Relative) {
			revision := ""
			if row.ID > 0 && !row.Symlink {
				revision = revisionOf(row)
			}
			result.Entries = append(result.Entries, ListedAsset{Entry: row, Revision: revision})
		}
	}
	return result, nil
}
