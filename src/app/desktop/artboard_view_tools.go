package desktop

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const artboardToolPrefix = "gasset.ui.preview."

var errInactiveArtboardView = errors.New("UI Preview is not active in the granted workspace")

type artboardSelectInput struct {
	ResourceID string `json:"resource_id,omitempty" jsonschema:"decimal ID of an indexed UI Preview canvas"`
	Event      string `json:"event,omitempty"`
	Value      string `json:"value,omitempty" jsonschema:"one-based position on the current canvas page; 0 leaves the current selection unchanged"`
}

type artboardNavigateInput struct {
	Direction string  `json:"direction" jsonschema:"previous or next"`
	ViewID    *string `json:"view_id,omitempty"`
	Event     string  `json:"event,omitempty"`
	Value     string  `json:"value,omitempty"`
}

type artboardNavigation struct {
	Changed     bool   `json:"changed"`
	ResourceID  string `json:"resource_id"`
	CanPrevious bool   `json:"can_previous"`
	CanNext     bool   `json:"can_next"`
}

type artboardFocusInput struct {
	ScreenID *string `json:"screen_id,omitempty" jsonschema:"screen ID, or empty for all screens"`
	Event    string  `json:"event,omitempty"`
	Value    string  `json:"value,omitempty" jsonschema:"native selector index; zero selects all screens"`
}

type artboardViewState struct {
	ResourceID   string                   `json:"resource_id"`
	RootID       string                   `json:"root_id"`
	Path         string                   `json:"path"`
	FileRevision string                   `json:"file_revision"`
	ScreenID     string                   `json:"screen_id"`
	ThemeMode    string                   `json:"theme_mode"`
	Viewport     documents.CanvasViewport `json:"viewport"`
	Diagnostics  []artboard.SourceProblem `json:"diagnostics"`
}

type artboardPresentation struct {
	Presentation string `json:"presentation"`
}

func (d *Desktop) registerArtboardViewTools(server *mcp.Server, session *library.Session, providers *plugins.Host, writes bool) func() {
	var registration sync.Mutex
	var registered string
	refresh := func() {
		registration.Lock()
		defer registration.Unlock()
		_, provider, enabled := providers.ResourceType("artboards", "artboard")
		if !enabled || !provider.Builtin {
			if registered != "" {
				server.RemoveTools(artboardToolPrefix+"view_state", artboardToolPrefix+"select_canvas", artboardToolPrefix+"focus_screen",
					artboardToolPrefix+"back", artboardToolPrefix+"export_image", artboardToolPrefix+"theme_mode", artboardToolPrefix+"viewport",
					artboardToolPrefix+"browse_canvases", artboardToolPrefix+"navigate_target")
				for _, suffix := range artboardBrowserToolSuffixes {
					server.RemoveTools(artboardToolPrefix + suffix)
				}
				registered = ""
			}
			return
		}
		if registered != provider.Generation {
			registered = provider.Generation
			d.addArtboardViewTools(server, session, provider.ID, provider.Generation)
			d.registerArtboardExportTool(server, session, provider.ID, provider.Generation, writes)
			d.registerArtboardViewportTool(server, session, provider.ID, provider.Generation)
			d.registerArtboardBrowserTools(server, session, provider.ID, provider.Generation)
		}
	}
	refresh()
	return refresh
}

func (d *Desktop) artboardScopeActive(session *library.Session, provider, generation string) bool {
	if d.closing || d.paneSession(d.browser()) != session || d.pluginUI.show || d.git.show || d.remote.active != "" {
		return false
	}
	current, available := d.providers.Find(provider)
	return available && current.Builtin && current.Generation == generation && d.providers.ScopeAvailable(session.Scope())
}

func (d *Desktop) activeArtboardView(session *library.Session, provider, generation string) bool {
	preview := &d.preview
	return d.artboardScopeActive(session, provider, generation) && preview.full && preview.renderer == "uipreview" &&
		preview.session == session && preview.pane == d.browser() &&
		preview.owner == (sdk.OwnerRef{ProviderID: provider, Generation: generation, Scope: session.Scope()})
}

func (d *Desktop) activeArtboardBrowser(session *library.Session, provider, generation string) bool {
	return d.artboardScopeActive(session, provider, generation) && d.shellPage == provider && d.browser().kind == "artboard" &&
		!d.preview.full && !d.preview.quick && d.preview.markdown == nil && d.preview.markdownRequest == nil
}

func (d *Desktop) artboardState(open bool) artboardViewState {
	state := artboardViewState{ThemeMode: "active", Viewport: documents.CanvasViewport{Scale: 1}, Diagnostics: []artboard.SourceProblem{}}
	if pane := d.browser(); pane != nil {
		state.ThemeMode = string(pane.artboardTheme.current())
	}
	if !open {
		if pane := d.browser(); pane != nil && pane.artboardViewport.Scale > 0 {
			state.Viewport = pane.artboardViewport
		}
		return state
	}
	preview := &d.preview
	state.ResourceID = strconv.FormatInt(preview.entry.ID, 10)
	state.RootID, state.Path, state.FileRevision, state.ScreenID = preview.entry.RootID, preview.entry.Relative, preview.artboardRevision, preview.screen
	state.Viewport = preview.bridge.CanvasViewport(preview.revision)
	if preview.artboardProblem != nil {
		state.Diagnostics = append(state.Diagnostics, *preview.artboardProblem)
	}
	return state
}

func (d *Desktop) addArtboardViewTools(server *mcp.Server, session *library.Session, provider, generation string) {
	owner := sdk.OwnerRef{ProviderID: provider, Generation: generation, Scope: session.Scope()}
	view := func() bool { return d.activeArtboardView(session, provider, generation) }
	browser := func() bool { return d.activeArtboardBrowser(session, provider, generation) }
	completeView := func(complete func(artboardViewState, error)) func(error) {
		return func(err error) {
			var issue artboard.Diagnostic
			if err == nil || errors.As(err, &issue) {
				if view() {
					complete(d.artboardState(true), nil)
					return
				}
				err = errInactiveArtboardView
			}
			complete(artboardViewState{}, err)
		}
	}
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "view_state", Description: "Read the active UI Preview canvas, physical source revision, viewport and diagnostics."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, artboardViewState, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardViewState, error)) {
				open := view()
				if !open && !browser() {
					complete(artboardViewState{}, errInactiveArtboardView)
					return
				}
				complete(d.artboardState(open), nil)
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "select_canvas", Description: "Open an indexed canvas in the active UI Preview feature."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardSelectInput) (*mcp.CallToolResult, artboardViewState, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardViewState, error)) {
				if !browser() && !view() {
					complete(artboardViewState{}, errInactiveArtboardView)
					return
				}
				pane := d.browser()
				resourceID := input.ResourceID
				if resourceID == "" {
					picker := d.artboardCanvasPickerFor(pane, session, owner)
					index, err := strconv.Atoi(input.Value)
					if err != nil || index < 0 || index > len(picker.page.Items) {
						complete(artboardViewState{}, errors.New("expected a canvas resource ID or current page position"))
						return
					}
					if index == 0 {
						complete(d.artboardState(view()), nil)
						return
					}
					resourceID = picker.page.Items[index-1].ResourceID
				}
				d.openIndexedArtboard(ctx, pane, session, owner, resourceID, true, completeView(complete))
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "browse_canvases", Description: "Page through indexed UI Preview canvases without changing the open document."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardCanvasBrowseInput) (*mcp.CallToolResult, artboardCanvasBrowseResult, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardCanvasBrowseResult, error)) {
				if !browser() && !view() {
					complete(artboardCanvasBrowseResult{}, errInactiveArtboardView)
					return
				}
				pane := d.browser()
				d.browseArtboardCanvases(ctx, pane, d.artboardCanvasPickerFor(pane, session, owner), input.Direction, complete)
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "navigate_target", Description: "Open the previous or next canvas from the originating directory list."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardNavigateInput) (*mcp.CallToolResult, artboardNavigation, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardNavigation, error)) {
				if !view() {
					complete(artboardNavigation{}, errInactiveArtboardView)
					return
				}
				var direction int
				switch input.Direction {
				case "previous":
					direction = -1
				case "next":
					direction = 1
				default:
					complete(artboardNavigation{}, errors.New("expected a canvas target direction of previous or next"))
					return
				}
				done := func(changed bool, err error) {
					if err != nil || !view() {
						if err == nil {
							err = errInactiveArtboardView
						}
						complete(artboardNavigation{}, err)
						return
					}
					complete(artboardNavigation{
						Changed: changed, ResourceID: strconv.FormatInt(d.preview.entry.ID, 10),
						CanPrevious: d.artboardCanNavigate(-1), CanNext: d.artboardCanNavigate(1),
					}, nil)
				}
				if input.ViewID != nil && *input.ViewID != d.preview.revision {
					done(false, nil)
					return
				}
				d.navigateArtboardTarget(ctx, direction, done)
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "focus_screen", Description: "Fit one screen or all screens of the active UI Preview canvas."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardFocusInput) (*mcp.CallToolResult, artboardViewState, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardViewState, error)) {
				if !view() {
					complete(artboardViewState{}, errInactiveArtboardView)
					return
				}
				id, err := input.selectedScreen(d.preview.screens)
				if err != nil {
					complete(artboardViewState{}, err)
					return
				}
				d.focusArtboardScreen(ctx, id, func(err error) {
					if err != nil {
						complete(artboardViewState{}, err)
						return
					}
					completeView(complete)(nil)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "theme_mode", Description: "Use the current, light or dark palette for the active UI Preview view."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input artboardThemeInput) (*mcp.CallToolResult, artboardViewState, error) {
			mode, err := input.selectedMode()
			if err != nil {
				return nil, artboardViewState{}, err
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardViewState, error)) {
				if !view() && !browser() {
					complete(artboardViewState{}, errInactiveArtboardView)
					return
				}
				d.changeArtboardTheme(ctx, d.browser(), mode, func(err error) {
					open := view()
					if err == nil && !open && !browser() {
						err = errInactiveArtboardView
					}
					complete(d.artboardState(open), err)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: artboardToolPrefix + "back", Description: "Leave the current canvas or go back in the open folder browser."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, artboardPresentation, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(artboardPresentation, error)) {
				if view() {
					d.closeArtboardPreview()
					complete(artboardPresentation{Presentation: "pane"}, nil)
					return
				}
				pane := d.browser()
				if !browser() || !pane.browsingDocuments {
					complete(artboardPresentation{}, errInactiveArtboardView)
					return
				}
				folders := d.diagramBrowserFor(pane, session)
				if !diagramDirectoryCanBack(folders, session.Workspace.Roots) {
					d.showDocumentHistory(pane)
					complete(artboardPresentation{Presentation: "pane"}, nil)
					return
				}
				d.backDiagramFolderAndLoad(pane, folders, func(err error) {
					if err == nil && !browser() {
						err = errInactiveArtboardView
					}
					complete(artboardPresentation{Presentation: "pane"}, err)
				})
			})
			return nil, result, err
		})
}

func (input artboardFocusInput) selectedScreen(screens []documents.Screen) (string, error) {
	if input.ScreenID != nil && (*input.ScreenID == "" || slices.ContainsFunc(screens, func(screen documents.Screen) bool { return screen.ID == *input.ScreenID })) {
		return *input.ScreenID, nil
	}
	if input.ScreenID == nil {
		if index, err := strconv.Atoi(input.Value); err == nil && index >= 0 && index <= len(screens) {
			if index == 0 {
				return "", nil
			}
			return screens[index-1].ID, nil
		}
	}
	return "", errors.New("unknown UI Preview screen ID")
}

func (d *Desktop) focusArtboardScreen(ctx context.Context, id string, complete func(error)) {
	preview := &d.preview
	if preview.session == nil || preview.loading || preview.reloading {
		complete(errors.New("the UI Preview canvas is not ready"))
		return
	}
	d.loadPreviewScreen(ctx, preview.pane, preview.entry, false, id, preview.artboardDirect, preview.artboardOrigin, complete)
	preview.historyOpenRevision = ""
}

func (d *Desktop) navigateArtboardTarget(ctx context.Context, direction int, complete func(bool, error)) {
	preview := &d.preview
	if err := ctx.Err(); err != nil {
		complete(false, err)
		return
	}
	index := d.artboardNeighbor(direction)
	if origin := preview.artboardOrigin; origin != nil {
		pane, session, owner, revision := preview.pane, preview.session, preview.owner, preview.revision
		current := func() bool {
			return ctx.Err() == nil && preview.revision == revision && origin.browser.location == origin.location &&
				d.activeArtboardView(session, owner.ProviderID, owner.Generation)
		}
		if index < 0 && d.artboardCanPage(direction) {
			cursor := origin.location.cursor
			d.loadDiagramPage(pane, origin.browser, false, func(err error) {
				if err == nil && !current() {
					err = context.Canceled
				}
				if err == nil && (origin.location.cursor != cursor || d.artboardNeighbor(direction) >= 0) {
					d.navigateArtboardTarget(ctx, direction, complete)
				} else {
					complete(false, err)
				}
			})
			return
		}
		if index >= 0 {
			d.openDiagramItem(ctx, pane, origin.browser, index, true, current,
				func(_ diagramPresentation, err error) { complete(err == nil, err) })
			return
		}
	}
	if index < 0 {
		complete(false, nil)
		return
	}
	id := strconv.FormatInt(preview.pane.rows[index].ID, 10)
	d.openIndexedArtboard(ctx, preview.pane, preview.session, preview.owner, id, false, func(err error) {
		complete(err == nil, err)
	})
}
