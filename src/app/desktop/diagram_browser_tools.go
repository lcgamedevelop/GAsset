package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var artboardBrowserToolSuffixes = [...]string{"directory_state", "directory_navigate", "directory_search",
	"directory_mode", "directory_item", "directory_retry"}

var diagramBrowserToolSuffixes = append([]string{"refresh", "search", "root", "more"}, artboardBrowserToolSuffixes[:]...)

type diagramDirectoryPage struct {
	Offset int  `json:"offset,omitempty" jsonschema:"zero-based offset in the current directory or search results"`
	Limit  *int `json:"limit,omitempty" jsonschema:"rows to return from 1 to 48, defaults to 32"`
}

type diagramDirectoryInput struct {
	diagramViewInput
	RootID string `json:"root_id" jsonschema:"mounted root ID or empty for the mount picker"`
	Path   string `json:"path" jsonschema:"directory path relative to the mounted root"`
}

type diagramDirectorySearch struct {
	diagramViewInput
	Query *string `json:"query,omitempty" jsonschema:"file name, title or path substring; empty clears the search"`
}

type diagramDirectoryMode struct {
	diagramViewInput
	Mode string `json:"mode" jsonschema:"list or grid"`
}

type diagramDirectoryItemInput struct {
	diagramViewInput
	ItemID string `json:"item_id,omitempty" jsonschema:"ID of a row from directory_state"`
	Key    string `json:"key,omitempty" jsonschema:"optional current location guard for a native row event"`
}

type diagramDirectoryRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RootID     string `json:"root_id"`
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	ResourceID string `json:"resource_id,omitempty"`
}

type diagramDirectoryState struct {
	RootID   string                `json:"root_id"`
	Path     string                `json:"path"`
	Query    string                `json:"query"`
	Mode     string                `json:"mode"`
	Selected string                `json:"selected"`
	Loading  bool                  `json:"loading"`
	Complete bool                  `json:"complete"`
	Error    string                `json:"error"`
	Total    int                   `json:"total"`
	Items    []diagramDirectoryRow `json:"items"`
}

type diagramSearchResult struct {
	Query string `json:"query"`
}

type diagramRootInput struct {
	Event string `json:"event,omitempty"`
	Value string `json:"value" jsonschema:"string index of the mounted folder, one-based; 0 selects the mount picker"`
}

type diagramRootResult struct {
	RootID string `json:"root_id"`
}

type diagramMoreResult struct {
	Visible int `json:"visible"`
}

type diagramBrowserBinding struct {
	d                          *Desktop
	session                    *library.Session
	provider, generation, kind string
}

func (b diagramBrowserBinding) current(allowViewer bool) (*browser, *diagramBrowser) {
	d := b.d
	pane := d.browser()
	if pane == nil || !pane.browsingDocuments || b.session.Context.Err() != nil ||
		pane.kind != b.kind || pane.collectionProvider != b.provider {
		return nil, nil
	}
	if b.kind == "artboard" {
		if d.activeArtboardBrowser(b.session, b.provider, b.generation) ||
			allowViewer && d.activeArtboardView(b.session, b.provider, b.generation) {
			return pane, d.diagramBrowserFor(pane, b.session)
		}
		return nil, nil
	}
	provider, available := d.providers.Find(b.provider)
	if d.closing || d.pluginUI.show || d.git.show || d.remote.active != "" || d.paneSession(pane) != b.session ||
		!available || !provider.Builtin ||
		provider.Generation != b.generation || !d.providers.ScopeAvailable(b.session.Scope()) {
		return nil, nil
	}
	preview := &d.preview
	if preview.quick || preview.full && (!allowViewer || !d.activeDiagramView(b.session, b.provider, b.generation, b.kind)) ||
		preview.markdown != nil && preview.markdown.chooser && !allowViewer {
		return nil, nil
	}
	return pane, d.diagramBrowserFor(pane, b.session)
}

func (b diagramBrowserBinding) inactive() error {
	if b.kind == "artboard" {
		return errInactiveArtboardView
	}
	return errInactiveDiagramView
}

func invokeDiagramBrowser[Result any](ctx context.Context, b diagramBrowserBinding, allowViewer bool,
	apply func(*browser, *diagramBrowser, func(Result, error))) (Result, error) {
	return invokeDiagramView(ctx, b.d, b.session, func(complete func(Result, error)) {
		var empty Result
		pane, view := b.current(allowViewer)
		if pane == nil {
			complete(empty, b.inactive())
			return
		}
		apply(pane, view, func(result Result, err error) {
			if ctx.Err() != nil {
				complete(empty, ctx.Err())
				return
			}
			if focused, active := b.current(allowViewer); focused != pane || active != view {
				complete(empty, b.inactive())
				return
			}
			complete(result, err)
		})
	})
}

func addDiagramDirectoryTool[Input any](server *mcp.Server, name, description string,
	call func(context.Context, Input) (diagramDirectoryState, error)) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, diagramDirectoryState, error) {
			result, err := call(ctx, input)
			return nil, result, err
		})
}

func (b diagramBrowserBinding) registerDirectoryTools(server *mcp.Server, prefix string) {
	addDiagramDirectoryTool(server, prefix+"directory_state", "Read a page from the open folder browser. Use browse_folders to enter it.", b.state)
	addDiagramDirectoryTool(server, prefix+"directory_navigate", "Open a mounted folder in the document browser.", b.navigate)
	addDiagramDirectoryTool(server, prefix+"directory_search", "Search for documents in the current folder.", b.search)
	addDiagramDirectoryTool(server, prefix+"directory_mode", "Switch the document browser between Details and Thumbnails.", b.mode)
	addDiagramDirectoryTool(server, prefix+"directory_item", "Select or open a row from the current document browser.", b.item)
	addDiagramDirectoryTool(server, prefix+"directory_retry", "Reload the current document browser.", b.retry)
}

func (d *Desktop) registerArtboardBrowserTools(server *mcp.Server, session *library.Session, provider, generation string) {
	binding := diagramBrowserBinding{d, session, provider, generation, "artboard"}
	binding.registerDirectoryTools(server, artboardToolPrefix)
}

func (d *Desktop) registerDiagramBrowserTools(server *mcp.Server, session *library.Session, provider, generation, kind string) {
	binding := diagramBrowserBinding{d, session, provider, generation, kind}
	binding.registerDirectoryTools(server, diagramKey(kind, ""))
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "search"), Description: "Search the diagram browser with value, or clear the search."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramViewInput) (*mcp.CallToolResult, diagramSearchResult, error) {
			result, err := binding.search(ctx, diagramDirectorySearch{diagramViewInput: input})
			return nil, diagramSearchResult{Query: result.Query}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "root"), Description: "Select a mounted folder by its one-based order."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input diagramRootInput) (*mcp.CallToolResult, diagramRootResult, error) {
			rootID, err := diagramMountedRootAt(session.Workspace.Roots, input.Value)
			if err != nil {
				return nil, diagramRootResult{}, err
			}
			result, err := binding.navigate(ctx, diagramDirectoryInput{RootID: rootID})
			return nil, diagramRootResult{RootID: result.RootID}, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "more"), Description: "Load another page of diagram rows and return the loaded count."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ diagramViewInput) (*mcp.CallToolResult, diagramMoreResult, error) {
			result, err := invokeDiagramBrowser(ctx, binding, false, func(pane *browser, view *diagramBrowser,
				complete func(diagramMoreResult, error)) {
				d.loadDiagramPage(pane, view, false, func(err error) {
					complete(diagramMoreResult{Visible: len(view.location.items)}, err)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: diagramKey(kind, "refresh"), Description: "Refresh the current diagram or reload its browser."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ diagramViewInput) (*mcp.CallToolResult, diagramPresentation, error) {
			result, err := binding.refresh(ctx)
			return nil, result, err
		})
}

func (b diagramBrowserBinding) state(ctx context.Context, input diagramDirectoryPage) (diagramDirectoryState, error) {
	limit := 32
	if input.Limit != nil {
		limit = *input.Limit
	}
	if input.Offset < 0 || limit < 1 || limit > 48 {
		return diagramDirectoryState{}, errors.New("expected a nonnegative offset and a limit from 1 to 48")
	}
	return invokeDiagramBrowser(ctx, b, true, func(pane *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		finish := func(err error) { complete(view.directoryState(input.Offset, limit), err) }
		location := view.location
		if input.Offset > 0 && input.Offset > len(location.items)-limit && location.cursor != "" &&
			!location.incomplete && location.problem == "" && !b.d.preview.full {
			b.d.loadDiagramPage(pane, view, false, finish)
			return
		}
		finish(nil)
	})
}

func (b diagramBrowserBinding) navigate(ctx context.Context, input diagramDirectoryInput) (diagramDirectoryState, error) {
	if input.RootID == "" && input.Path != "" || len(input.Path) > 4096 || !library.ValidTransferPath(input.Path) ||
		input.RootID != "" && !slices.ContainsFunc(b.session.Workspace.Roots, func(root library.Root) bool {
			return root.ID == input.RootID && root.Path != ""
		}) {
		return diagramDirectoryState{}, errors.New("expected a directory in the granted workspace")
	}
	return invokeDiagramBrowser(ctx, b, false, func(pane *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		navigate := func(err error) {
			if err != nil {
				complete(diagramDirectoryState{}, err)
				return
			}
			b.d.navigateDiagramFolderAndLoad(pane, view, input.RootID, input.Path,
				func(err error) { complete(view.directoryState(0, 32), err) })
		}
		if input.Path == "" {
			navigate(nil)
			return
		}
		location := view.location
		go func() {
			_, err := b.session.ResolveFolder(ctx, input.RootID, input.Path)
			b.d.window.Update(func() {
				if focused, active := b.current(false); ctx.Err() != nil || focused != pane || active != view || view.location != location {
					err = context.Canceled
				}
				navigate(err)
			})
		}()
	})
}

func (b diagramBrowserBinding) search(ctx context.Context, input diagramDirectorySearch) (diagramDirectoryState, error) {
	query := input.Value
	if input.Query != nil {
		query = *input.Query
	}
	if len(query) > 4096 {
		return diagramDirectoryState{}, errors.New("the directory query may contain up to 4096 UTF-8 bytes")
	}
	return invokeDiagramBrowser(ctx, b, false, func(pane *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		b.d.searchDiagramFolderAndLoad(pane, view, query, func(err error) { complete(view.directoryState(0, 32), err) })
	})
}

func (b diagramBrowserBinding) mode(ctx context.Context, input diagramDirectoryMode) (diagramDirectoryState, error) {
	if input.Mode != "list" && input.Mode != "grid" {
		return diagramDirectoryState{}, errors.New("expected list or grid display mode")
	}
	return invokeDiagramBrowser(ctx, b, false, func(_ *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		view.location.grid = input.Mode == "grid"
		complete(view.directoryState(0, 32), nil)
	})
}

func (b diagramBrowserBinding) retry(ctx context.Context, _ diagramViewInput) (diagramDirectoryState, error) {
	return invokeDiagramBrowser(ctx, b, false, func(pane *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		b.d.loadDiagramPage(pane, view, true, func(err error) { complete(view.directoryState(0, 32), err) })
	})
}

func (b diagramBrowserBinding) item(ctx context.Context, input diagramDirectoryItemInput) (diagramDirectoryState, error) {
	return invokeDiagramBrowser(ctx, b, true, func(pane *browser, view *diagramBrowser, complete func(diagramDirectoryState, error)) {
		finish := func(err error) { complete(view.directoryState(0, 32), err) }
		if current, _ := b.current(false); current != pane {
			finish(b.inactive())
			return
		}
		location := view.location
		if input.Key != "" && input.Key != location.id {
			finish(nil)
			return
		}
		if input.Event == "viewport" && b.kind == "artboard" {
			var visible struct {
				Key   string `json:"key"`
				First *int   `json:"first"`
				Last  *int   `json:"last"`
			}
			if err := json.Unmarshal([]byte(input.Value), &visible); err != nil || visible.Key == "" {
				finish(errors.New("invalid directory viewport event"))
				return
			}
			if visible.Key == location.id && (visible.First == nil || visible.Last == nil ||
				*visible.First < 0 || *visible.Last < *visible.First) {
				finish(errors.New("invalid directory viewport range"))
				return
			}
			// MyGo reports the actual range through the shared table and grid controls.
			finish(nil)
			return
		}
		id := input.ItemID
		if id == "" {
			id = input.Value
		}
		for i, row := range location.items {
			if location.rowID(i) != id {
				continue
			}
			switch input.Event {
			case "select":
				location.selected = i
				finish(nil)
			case "left":
				location.selected = i
				b.d.backDiagramFolderAndLoad(pane, view, finish)
			case "", "open", "right", "click", "double_click":
				location.selected = i
				if row.Entry.Directory {
					b.d.navigateDiagramFolderAndLoad(pane, view, row.Entry.RootID, row.Entry.Relative, finish)
					return
				}
				current := func() bool {
					focused, active := b.current(false)
					return focused == pane && active == view && view.location == location
				}
				b.d.openDiagramItem(ctx, pane, view, i, false, current, func(_ diagramPresentation, err error) { finish(err) })
			default:
				finish(errors.New("unknown directory row event"))
			}
			return
		}
		if id == "" && input.Event == "select" {
			finish(nil)
			return
		}
		finish(errors.New("the document row is no longer available"))
	})
}

func (b diagramBrowserBinding) refresh(ctx context.Context) (diagramPresentation, error) {
	return invokeDiagramView(ctx, b.d, b.session, func(complete func(diagramPresentation, error)) {
		if b.d.activeDiagramView(b.session, b.provider, b.generation, b.kind) {
			b.d.refreshDiagramPreviewAndWait(func(err error) {
				if err == nil && !b.d.activeDiagramView(b.session, b.provider, b.generation, b.kind) {
					err = errInactiveDiagramView
				}
				complete(diagramPresentation{Presentation: "full_window"}, err)
			})
			return
		}
		pane, view := b.current(false)
		if pane == nil {
			complete(diagramPresentation{}, errInactiveDiagramView)
			return
		}
		b.d.loadDiagramPage(pane, view, true, func(err error) {
			if focused, active := b.current(false); err == nil && (focused != pane || active != view) {
				err = errInactiveDiagramView
			}
			complete(diagramPresentation{Presentation: "pane"}, err)
		})
	})
}

func (l *diagramLocation) rowID(index int) string { return "entry-" + l.id + "-" + l.key(index) }

func (v *diagramBrowser) directoryState(offset, limit int) diagramDirectoryState {
	l := v.location
	mode := "list"
	if l.grid {
		mode = "grid"
	}
	result := diagramDirectoryState{RootID: l.root, Path: l.directory, Query: l.query, Mode: mode,
		Loading: v.loading, Complete: l.loaded && !v.loading && !l.incomplete && l.cursor == "" && l.problem == "",
		Error: l.problem, Total: len(l.items), Items: make([]diagramDirectoryRow, 0)}
	if l.selected >= 0 && l.selected < len(l.items) {
		result.Selected = l.rowID(l.selected)
	}
	start := min(offset, len(l.items))
	end := start + min(limit, len(l.items)-start)
	for index := start; index < end; index++ {
		entry := l.items[index].Entry
		row := diagramDirectoryRow{ID: l.rowID(index), Name: diagramItemName(l, l.items[index]),
			RootID: entry.RootID, Path: entry.Relative, Kind: "directory"}
		if !entry.Directory {
			row.Kind, row.ResourceID = "file", strconv.FormatInt(entry.ID, 10)
		}
		result.Items = append(result.Items, row)
	}
	return result
}

func diagramMountedRootAt(roots []library.Root, value string) (string, error) {
	index := 0
	if text := strings.TrimSpace(value); text != "" {
		var err error
		index, err = strconv.Atoi(text)
		if err != nil || index < 0 {
			return "", errors.New("expected a mounted folder position")
		}
	}
	if index == 0 {
		return "", nil
	}
	for _, root := range roots {
		if root.Path != "" {
			index--
			if index == 0 {
				return root.ID, nil
			}
		}
	}
	return "", errors.New("the mounted folder position is outside the workspace")
}
