package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestFeatureSwitchRetainsFolderModeAndFilePane(t *testing.T) {
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	const workspace = "workspace"
	place := library.ViewState{RootID: "root", Directory: "assets/models", Mode: "Grid"}
	group := newFilePaneGroup(workspace, place)
	pane := group.first()
	pane.selected, pane.search = 3, "material"
	pane.entries = make(map[int64]library.Entry)
	pane.tree.selected = 4
	pane.pathNav.editing, pane.pathNav.draft = true, "assets/"
	d := &Desktop{
		settings:  library.Settings{Active: workspace},
		filePanes: map[string]*filePaneGroup{workspace: group},
		session:   &library.Session{Context: t.Context()},
		providers: providers,
		preview:   previewState{bridge: &documents.Bridge{}},
	}
	d.openFeature("class-diagrams", "Class Diagrams", "class")
	if pane.browsingDocuments {
		t.Fatal("a new plugin page opened in folder mode")
	}
	d.browseDocumentFolders(pane)
	location := newDiagramLocation("root", "assets/diagrams", "model")
	location.grid, location.selected = true, 2
	pane.diagrams = map[string]*diagramBrowser{"class": {location: location}}
	d.openFeature("mind-maps", "Mind Maps", "mindmap")
	if pane.browsingDocuments {
		t.Fatal("the mind map page inherited the class diagram folder mode")
	}
	d.openFeature("files", "Files", "")
	if d.browser() != pane || pane.place != place || pane.selected != 3 || pane.search != "material" ||
		pane.tree.selected != 4 || !pane.pathNav.editing || pane.pathNav.draft != "assets/" {
		t.Fatal("switching back to Files changed its browsing state")
	}
	d.openFeature("class-diagrams", "Class Diagrams", "class")
	if !pane.browsingDocuments || pane.diagrams["class"].location != location || location.selected != 2 || !location.grid {
		t.Fatal("switching back to Class Diagrams lost the folder page")
	}
	d.openFeature("class-diagrams", "Class Diagrams", "class")
	if !pane.browsingDocuments {
		t.Fatal("reselecting the active plugin changed its page")
	}
	if !d.selectFeature("class-diagrams", "Class Diagrams", "class", openFeatureHistory) || pane.browsingDocuments {
		t.Fatal("an explicit history request did not override the remembered folder page")
	}
}

func TestSuspendingDocumentKeepsEntryAndViewportInItsPane(t *testing.T) {
	root := library.Root{ID: "root", Path: t.TempDir()}
	workspace := library.Workspace{ID: "first", Roots: []library.Root{root}}
	session := &library.Session{Context: t.Context(), Workspace: workspace, Generation: "generation"}
	entry := library.Entry{ID: 1, RootID: root.ID, Relative: "design/overview.mmd"}
	place := library.ViewState{RootID: root.ID, Directory: "design", Mode: "Details"}
	group := newFilePaneGroup(workspace.ID, place)
	pane := group.first()
	otherGroup := newFilePaneGroup("second", place)
	ready := make(chan struct{})
	close(ready)
	position := documents.ViewportPosition{Scale: 1.75, X: 210, Y: 250}
	d := &Desktop{
		settings:  library.Settings{Active: workspace.ID},
		filePanes: map[string]*filePaneGroup{workspace.ID: group, "second": otherGroup},
		sessions:  map[string]*sessionOpen{workspace.ID: {done: ready, value: session}},
		preview: previewState{
			bridge: &documents.Bridge{}, full: true, ready: true, renderer: "mermaid",
			entry: entry, pane: pane, session: session, returnTo: returnToFiles,
			owner: sdk.OwnerRef{Scope: session.Scope()}, source: true, diagramPosition: position,
		},
	}
	preview := d.preview
	d.suspendDocumentPage()
	saved := pane.documentPages[""].viewer
	if d.preview.full || saved == nil || saved.entry != entry || saved.root != root ||
		saved.owner.Scope != session.Scope() || !saved.source || saved.viewport != position || saved.pendingOpen {
		t.Fatalf("unexpected suspended viewer: %+v", saved)
	}
	if otherGroup.first().documentPages[""].viewer != nil {
		t.Fatal("the viewer leaked to a different workspace")
	}
	preview.historyOpenRevision = "restored"
	d.preview = preview
	d.applyRememberedDocument(saved)
	if d.preview.historyOpenRevision != "" || d.preview.initialViewport != position {
		t.Fatal("restoring a ready viewer would add a second open or change its viewport")
	}
	d.closeDocumentPreview()
	d.suspendDocumentPage()
	if pane.documentPages[""].viewer != nil {
		t.Fatal("Back left a viewer to reopen during a later switch")
	}
}

func TestRememberedEntryRechecksItsCurrentSource(t *testing.T) {
	ctx := t.Context()
	root := library.Root{ID: "root", Path: t.TempDir()}
	name := filepath.Join(root.Path, "example.mmd")
	if err := os.WriteFile(name, []byte("mindmap\n  root"), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := library.OpenCatalog(ctx, filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if err := catalog.Scan(ctx, root, ".", func(string) library.FileType {
		return library.FileType{ID: "mindmap", Provider: "mind-maps"}
	}); err != nil {
		t.Fatal(err)
	}
	entries, err := catalog.List(ctx, library.Query{RootID: root.ID, Directory: "."})
	if err != nil || len(entries) != 1 {
		t.Fatalf("the source was not indexed: %v, %v", entries, err)
	}
	session := &library.Session{Context: ctx, Catalog: catalog, Workspace: library.Workspace{Roots: []library.Root{root}}}
	saved := &rememberedDocument{root: root, entry: entries[0], renderer: "mermaid"}
	body := []byte("mindmap\n  root\n    Child")
	if err := os.WriteFile(name, body, 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := readRememberedEntry(ctx, session, saved, root)
	if err != nil || entry.Size != int64(len(body)) {
		t.Fatalf("resume did not read the current source metadata: %+v, %v", entry, err)
	}
	if err := os.WriteFile(name, []byte("classDiagram\n  class Other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRememberedEntry(ctx, session, saved, root); err == nil {
		t.Fatal("resume accepted a source whose type changed before the next scan")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if _, err := readRememberedEntry(ctx, session, saved, root); err == nil {
		t.Fatal("resume accepted an indexed source after it was deleted")
	}
}
