package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDocumentViewersKeepWorkspaceSidebar(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")

	workspace := library.Workspace{ID: "work", Name: "Design Workspace"}
	place := library.ViewState{RootID: "assets", Directory: "design", Mode: "Details"}
	for _, fixture := range []struct {
		name, kind, provider, renderer, historyBack string
	}{
		{"types.mmd", "class", "class-diagrams", "mermaid", "Back to Class Diagram History"},
		{"outline.mmd", "mindmap", "mind-maps", "mermaid", "Back to Mind Map History"},
		{"main.uipreview", "artboard", "artboards", "uipreview", "Back to UI Preview History"},
	} {
		for _, origin := range []string{"files", "history"} {
			t.Run(fixture.kind+"/"+origin, func(t *testing.T) {
				session := &library.Session{Context: t.Context(), Workspace: workspace}
				group := newFilePaneGroup(workspace.ID, place)
				pane := group.first()
				pane.selected = 0
				entry := library.Entry{ID: 1, Name: fixture.name, RootID: place.RootID, Relative: place.Directory + "/" + fixture.name,
					Type: library.FileType{ID: fixture.kind, Provider: fixture.provider}}
				pane.rows = []library.Reference{entry.Reference()}
				pane.entries = map[int64]library.Entry{entry.ID: entry}
				d := &Desktop{
					settings:     library.Settings{Active: workspace.ID, Workspaces: []library.Workspace{workspace}, Sort: library.DefaultSort()},
					sidebarWidth: 242,
					filePanes:    map[string]*filePaneGroup{workspace.ID: group},
					session:      session,
					providers:    providers,
					sidebarShare: 42,
					pluginUI:     pluginState{settings: settingsState{values: preferences.DefaultDesktop()}},
				}
				target, backLabel := returnToFiles, "Back to Files"
				if origin == "history" {
					d.shellPage = fixture.provider
					pane.kind, pane.collectionProvider = fixture.kind, fixture.provider
					target, backLabel = returnToHistory, fixture.historyBack
				}
				tester := ui.NewTester(d.view, 800, 560)
				tester.SetLocale("en")
				tester.Frame()
				before, found := tester.Find(workspace.Name)
				if !found {
					t.Fatal("workspace sidebar is missing before opening the viewer")
				}

				preview := previewState{full: true, ready: true, renderer: fixture.renderer, entry: entry, pane: pane,
					session: session, bridge: &documents.Bridge{}, returnTo: target, diagramScale: 1, diagramFitScale: 1}
				if fixture.renderer == "uipreview" {
					preview.screens = []documents.Screen{{ID: "main", Name: "Main"}}
				}
				d.preview = preview
				tester.Frame()
				after, found := tester.Find(workspace.Name)
				if !found || before != after {
					t.Fatalf("workspace sidebar moved when opening the viewer: before %+v, after %+v", before, after)
				}
				pluginsLabel, found := tester.Find("Plugins")
				if !found || pluginsLabel.X >= d.sidebarSize {
					t.Fatal("plugin navigation is missing from the sidebar")
				}
				back, found := tester.Find(backLabel)
				if !found || back.X < d.sidebarSize || back.X+back.W > 800 {
					t.Fatalf("viewer Back is outside the workspace content: %+v", back)
				}
				formats := []string{"PNG"}
				if fixture.renderer == "mermaid" {
					formats = append(formats, "SVG")
				}
				for _, locale := range []struct {
					id, label string
					fontSize  int
				}{{"en", "Export", 13}, {"zh-Hans", "导出", 22}} {
					d.pluginUI.settings.values.FontSize = locale.fontSize
					tester.SetLocale(locale.id)
					tester.Frame()
					export, found := tester.AccessByRole(ui.RoleMenuButton, locale.label)
					bounds := export.Bounds
					if !found || export.Disabled || !export.Focusable || bounds.X < d.sidebarSize || bounds.X+bounds.W > 800 {
						t.Fatalf("viewer Export menu is unavailable in %s: %+v", locale.id, export)
					}
					tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
					if options := tester.Menu(); !slices.Equal(options, formats) {
						t.Fatalf("viewer export formats in %s = %v, want %v", locale.id, options, formats)
					}
					tester.Key(0, ui.KeyEscape)
					if len(tester.Menu()) != 0 || !d.preview.full {
						t.Fatal("Escape did not dismiss the menu while keeping the viewer open")
					}
					d.preview.choosingOutput = true
					tester.Frame()
					busy, found := tester.AccessByRole(ui.RoleMenuButton, locale.label)
					if !found || !busy.Disabled {
						t.Fatalf("viewer Export menu remains enabled during output selection: %+v", busy)
					}
					d.preview.choosingOutput = false
				}
				d.pluginUI.settings.values.FontSize = 13
				tester.SetLocale("en")
				tester.Frame()
				if fixture.renderer == "mermaid" {
					refresh, found := tester.Find("Refresh")
					if !found || refresh.X < d.sidebarSize || refresh.X+refresh.W > 800 {
						t.Fatalf("viewer Refresh is outside the workspace content: %+v", refresh)
					}
				}
				if origin == "history" {
					tester.Key(0, ui.KeyEscape)
				} else if err := tester.Click(backLabel); err != nil {
					t.Fatal(err)
				}
				if d.preview.full || d.browser() != pane || pane.place != place || pane.selected != 0 {
					t.Fatal("closing the viewer did not restore the source pane")
				}
				if origin == "history" {
					if _, found := tester.Find("History"); !found {
						t.Fatal("closing the viewer did not restore the plugin history")
					}
				} else {
					d.preview = preview
					tester.Frame()
					if err := tester.Click("Files"); err != nil {
						t.Fatal(err)
					}
					if !d.preview.full || pane.place != place || pane.selected != 0 {
						t.Fatal("reselecting Files changed its active viewer or source location")
					}
				}
			})
		}
	}
}

func TestDiagramSVGPublication(t *testing.T) {
	mounted := t.TempDir()
	outside := t.TempDir()
	session := &library.Session{Context: t.Context(), Workspace: library.Workspace{
		Roots: []library.Root{{ID: "assets", Path: mounted}},
	}}
	const original = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"><text>Asset</text></svg>`
	const replacement = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"><text>Updated</text></svg>`
	target := filepath.Join(mounted, "diagram.svg")
	input := previewSVGInput{Path: target}
	if err := input.validate(false); err == nil {
		t.Fatal("an explicit write was admitted with a read-only grant")
	}
	if err := (previewSVGInput{Path: filepath.Join(mounted, "diagram.png")}).validate(true); err == nil {
		t.Fatal("a non-SVG extension was admitted")
	}
	if err := input.validate(true); err != nil {
		t.Fatal(err)
	}
	if err := publishPreviewSVG(t.Context(), session, original, target, input); err != nil {
		t.Fatal(err)
	}
	if err := publishPreviewSVG(t.Context(), session, replacement, target, input); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected create-only collision, got %v", err)
	}
	assertSVG := func(path, wanted string) {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil || string(body) != wanted {
			t.Fatalf("read %s = %q, %v, want %q", path, body, err, wanted)
		}
	}
	assertSVG(target, original)
	input.ReplaceExisting = true
	if err := publishPreviewSVG(t.Context(), session, replacement, target, input); err != nil {
		t.Fatal(err)
	}
	assertSVG(target, replacement)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := publishPreviewSVG(canceled, session, original, target, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled write, got %v", err)
	}
	assertSVG(target, replacement)

	external := filepath.Join(outside, "external.svg")
	if err := publishPreviewSVG(t.Context(), session, original, external, previewSVGInput{Path: external}); err == nil {
		t.Fatal("MCP output escaped its mount")
	}
	if err := publishPreviewSVG(t.Context(), session, original, external, previewSVGInput{}); err != nil {
		t.Fatal(err)
	}
	assertSVG(external, original)
	escape := filepath.Join(mounted, "outside")
	if err := os.Symlink(outside, escape); err == nil {
		path := filepath.Join(escape, "external.svg")
		if err := publishPreviewSVG(t.Context(), session, replacement, path, previewSVGInput{Path: path, ReplaceExisting: true}); err == nil {
			t.Fatal("MCP followed an escaping directory symlink")
		}
		assertSVG(external, original)
	}
	link := filepath.Join(mounted, "link.svg")
	if err := os.Symlink(external, link); err == nil {
		if err := publishPreviewSVG(t.Context(), session, replacement, link, previewSVGInput{Path: link, ReplaceExisting: true}); err != nil {
			t.Fatal(err)
		}
		assertSVG(link, replacement)
		assertSVG(external, original)
	}
}

func TestDiagramSVGToolsFollowProviderAndGrant(t *testing.T) {
	ctx := t.Context()
	providers, err := plugins.OpenHost(ctx, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	server := mcp.NewServer(&mcp.Implementation{Name: "desktop-test"}, nil)
	session := &library.Session{Context: ctx}
	d := &Desktop{}
	refresh := d.registerDiagramViewTools(server, session, providers, false)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-test-client"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	for _, kind := range []string{"class", "mindmap"} {
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name:      diagramKey(kind, "export_svg"),
			Arguments: map[string]any{"path": filepath.Join(t.TempDir(), "diagram.svg")},
		})
		if err != nil || !result.IsError {
			t.Fatalf("%s export with a read-only grant: result %v, error %v", kind, result, err)
		}
		denied := slices.ContainsFunc(result.Content, func(content mcp.Content) bool {
			report, ok := content.(*mcp.TextContent)
			return ok && report.Text == "an explicit SVG path requires a writable local grant"
		})
		if !denied {
			t.Fatalf("%s explicit path did not reach the SVG grant check: %v", kind, result.Content)
		}
	}
	if err := providers.SetEnabled("class-diagrams", false); err != nil {
		t.Fatal(err)
	}
	refresh()
	page, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	class, mindmap := false, false
	for _, tool := range page.Tools {
		class = class || tool.Name == diagramKey("class", "export_svg")
		mindmap = mindmap || tool.Name == diagramKey("mindmap", "export_svg")
	}
	if class || !mindmap {
		t.Fatalf("SVG tool discovery after disabling Class Diagrams: class %t, mind map %t", class, mindmap)
	}
}
