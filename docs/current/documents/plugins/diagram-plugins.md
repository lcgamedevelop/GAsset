# Class Diagram and Mind Map Plugins

The `class-diagrams` and `mind-maps` providers contribute independent collections and viewer actions. [Provider manifest](../../../../src/framework/plugins/manifest.go)

## Browsing and Viewing

Class Diagrams and Mind Maps open their own recent history in the current workspace. Choose **Browse Folders** to open the plugin's saved mount, folder, search, selection, and display state. With one mounted folder, the browser opens it directly. With several mounts, it starts at Mounted folders. Use the path buttons or Back to change folders, and choose Details or Thumbnails on the same toolbar. Folder contents list each qualifying `.mmd`, `.mermaid`, or `.md` file once. A file tile shows the first block of the selected kind. [Document history](../document-history.md)

**Find by name or path** searches the current folder and its descendants. It matches diagram titles and source paths without regard to case. Search lists matching Markdown blocks individually by title, file name, and source line. Enter or double-click opens that exact block. Previous and next follow the directory or search order. Back or Esc returns to the list, restoring its selection and query. Clearing search restores the original browsing location. The viewer and toolbar stay in the workspace content area beside the sidebar. Wheel zooms at the pointer, dragging pans, and Source opens alongside the canvas.

With focus in the canvas, use Ctrl+F or Cmd+F to search the rendered SVG text labels. Search highlights and centers a match. Enter moves forward, Shift+Enter moves back, and Esc closes the search. Reload keeps the query and rebuilds matches. With no active match after reload, Enter selects the first match and Shift+Enter selects the last. [Viewer search](../../../../src/viewer/viewer.js)

For an indexed `.md` file in Files, choose **Open in Class Diagrams** or **Open in Mind Maps** from its menu. A single matching Mermaid block opens directly. When the selected kind has several matches, the original pane shows a choice of titles and source lines. Previous and next follow the chooser order. Back or Esc returns first to the chooser and then to Files. The source panel shows only the current block. Markdown sources are UTF-8 with a 192 KiB limit. The command checks the source revision before opening a choice or stepping to a neighbor.

The viewer follows saves to its current mounted source through the workspace watcher. It checks the physical source revision after a relevant hint, including an atomic save or a change that preserves file size and modification time. **Refresh** uses the same read and render path. A changed block keeps the current zoom, pan, and open Source panel. If the selected Markdown block only moves, the viewer updates its source line and reuses the image. Ambiguity, read failure, or invalid Mermaid keeps the last valid image and shows a diagnostic below the toolbar. Syntax diagnostics report one-based file lines and columns, including YAML front matter and the Markdown lines before a fenced block. The export actions become available again when a valid source is displayed.

Fit uses the full canvas. A white diagram sits against Graphite margins. Zoom displays the magnification relative to the original raster scale. **Export → PNG** uses the system save dialog and saves the whole white-backed diagram at 2× within the original size limits. The renderer rounds base width and height up before applying the scale. Class diagrams default to the colored Neo style and ELK layout. Mind maps default to CoSE Bilkent. If CoSE Bilkent fails because an edge path is missing, the viewer retries with tidy-tree while keeping the saved source intact. Authored layouts other than CoSE Bilkent retain their selection. The desktop and headless renderers embed subsets of Noto Sans SC for Latin, Greek, Cyrillic, CJK ideographs, kana, and supported punctuation, and Noto Sans KR for Hangul. Both load the subsets used by the diagram before measuring labels. Other characters use the platform fallback. Cached diagram thumbnails regenerate from the current recipe.

Choose **Export → SVG** to save the complete base diagram, including the original viewBox, white background, and bundled font subsets used by the scene. The file opens independently of GAsset. Authored platform fonts and external styles depend on the destination SVG viewer. Zoom, panning, search highlighting, and the zoom-detail layer do not change the file. This also applies to diagrams opened from a Markdown block. The native save dialog suggests the source basename with a `.svg` extension. Cancel closes the dialog without writing. The Export menu is disabled while the diagram is loading, invalid, or exporting. If the source or view changes before the picker returns, reopen the dialog from the current view. [Toolbar artboard](../../design/diagram-svg-export.uipreview) · [Export class diagram](../../class-diagrams/diagram-svg-export.mmd)

With title-only YAML frontmatter, the default class renderer reserves the retained 48 SVG units above the graph for the title. It centers the title on the graph and expands the frame if the text needs extra width. The base, zoom detail, thumbnail, and PNG share the framing rule. Explicit rendering settings and inline directives retain their authored geometry.

When a base image pixel covers more than one display pixel, the viewer draws the visible part with native SVG labels. Class diagrams use Classic details unless the source specifies a style. The detail stays aligned to the base image while zooming or panning. On each axis the image stays centered if it fits, or pans up to its edges if it is larger. At or below the threshold, for image-backed diagrams, or when detail rendering fails, the base stays visible. A failed source edit retains the previous base. Thumbnails and the exports use the base appearance at every zoom.

## Mind Map Source

Save UTF-8 and indent by one space per level. YAML `title` labels the file. `config.layout: tidy-tree` spreads first-level branches around the root. Use `config.htmlLabels: false` for an all-text map with many nodes. [Mermaid layouts](https://mermaid.js.org/syntax/mindmap.html#layouts) · [Feature mind map](../../../README.md#feature-mind-map)

```text
---
title: File Browsing
config:
  layout: tidy-tree
  htmlLabels: false
---
mindmap
 root((File Browsing))
  Path toolbar
   Parent directory
  File actions
   Copy path
```

## Plugin Navigation and Views

Open a standalone diagram from Files, a recent history entry, or the plugin's folder browser. Workspace and provider ownership scope the browser and viewer. Viewer Back restores the entry surface.

## MCP Read and Write

Use the grant for the workspace containing the file. Both enabled providers expose `list` to desktop and headless clients. Pass an optional `root_id`, `directory`, `query`, `cursor`, and `limit` to find standalone and fenced blocks. `items` contains their locator, title, root, path, and source line. Request the next page whenever `cursor` is present, including after an empty page. Restart the query if the catalog or continued source changes. `read(locator)` returns the exact Mermaid `body`, locator, path, and line. A locator holds the decimal `resource_id`, `block_id`, and `file_revision`. `list_blocks(resource_id)` and `read_block(locator)` operate on one Markdown file.

From Files or the matching diagram page in the granted workspace, the desktop exposes `open_resource(resource_id, content_revision?)` and `open(locator)`. These commands share the viewer and chooser handlers. The result uses `presentation: pane` for the chooser and `presentation: full_window` for the viewer beside the sidebar. It includes a locator when a block opens. Provider disablement withdraws its tools.

The matching foreground diagram accepts these commands through the local desktop grant.

| Suffix | Request and result |
| --- | --- |
| `navigate_target` | `direction` is `previous` or `next`. It follows directory, search, or chooser order and returns `changed`, `resource_id`, `block_id`, `can_previous`, and `can_next`. |
| `source` | Set `visible` or omit it to toggle. Returns `visible`. |
| `viewport` | Omit `action` to read the visible canvas. Actions are `fit`, `zoom_in`, `zoom_out`, and `set_scale` with positive `scale`. Returns `scale`, `fit_scale`, `center_x`, `center_y`, `resource_id`, and `block_id`. Scales use the same raster units as the toolbar. The center is in rendered image pixels. |
| `export_image` | Omit `path` to use the native save dialog. With a writable local grant, supply an absolute PNG path within a mounted folder. Programmatic export creates a new file unless `replace_existing` is true. On success returns `path`, `width`, and `height` of the full image. |
| `export_svg` | Omit `path` to open the native save dialog. With a writable local grant, supply an absolute SVG path within a mounted folder. An explicit path creates a new file unless `replace_existing` is true. On success returns `path` and the full scene's `width` and `height` in SVG units. |
| `back` | Returns to the original Files pane, history, folder browser, or block chooser, matching the on-screen Back button. Returns `presentation: pane`. |

While the viewer is hidden or owned by another workspace or provider, scoped viewer actions fail. The native picker permits the user to select a destination outside the mounted folders. Programmatic export rejects symbolic directory components. When replacement is requested for an existing leaf symbolic link, publication replaces the link entry itself and leaves the target untouched. Desktop view commands are unavailable on a headless host.

Use `browse_folders` to show the matching folder browser. There, `directory_state(offset?, limit?)` reports `root_id`, `path`, `query`, `mode`, `selected`, and the loaded rows. Use `directory_navigate(root_id, path)` to enter a mounted folder or pass empty strings to show the mount picker. `root(value)` selects a mount by its one-based position as text, with `"0"` for the picker. `directory_search(query)` and `search(value)` search or clear the current folder. `directory_mode(mode)` switches `list` or `grid`. Use `directory_item(item_id)` to open a current row. Pass `event: "select"` to select the row. `more` loads the next page and `directory_retry` reloads the directory. `refresh` uses the current diagram or browser refresh action and returns `presentation`. [History MCP tools](../document-history.md#local-mcp)

Both providers expose `validate(body)` for read and write grants. Submit standalone UTF-8 Mermaid source of up to 192 KiB. The shared Mermaid parser checks the syntax and requested kind. The result includes `valid` and a `diagnostics` array. Each diagnostic contains `line`, `column`, `severity`, and `message`.

Writable desktop and headless grants expose `create(root_id, path, body, request_key)` and `replace(locator, body, request_key)`. Create takes a mount-relative path ending in `.mmd`, `.mermaid`, `.MMD`, or `.MERMAID`. It validates the full body, creates missing parent folders, and writes the supplied bytes, including a BOM and line endings if supplied. An existing target conflicts. The result contains `root_id`, `path`, and a Write receipt. Undo removes the new file and keeps its parent folders.

Replace takes the full Mermaid body of the same diagram kind at the exact source revision. Source and candidate are limited to 192 KiB. The shared browser renderer validates a new replacement before the file service writes it. Markdown keeps its fence and surrounding bytes. Existing BOM and recorded line endings are preserved. The result contains the updated locator and a Replace receipt. A changed source revision requires a fresh locator.

Both receipts include `operation_id` and `undo_token`. A request key of 1 to 128 bytes replays the original receipt for the same input, including after a restart or undo. Changed input for the same key conflicts. Use the ordinary workspace undo tool with the returned token.

```mermaid
sequenceDiagram
    participant Client
    participant Ops as OperationSystem
    participant Docs as DiagramDocuments
    participant File as FileService
    participant View as DiagramViewModel
    participant Renderer as MermaidRenderer
    Client->>Ops: list, then read(locator)
    Ops->>Docs: Invoke in workspace
    Docs->>File: Read scoped source
    File-->>Client: Source and revision through operation
    Client->>Ops: replace(locator, body, request_key)
    Ops->>Docs: Validate kind and block
    Docs->>File: Recheck, plan, and publish
    File-->>Client: Receipt and locator through operation
    File-->>View: ResourceSystem publishes a source change
    View->>Docs: Reload changed source
    Docs->>Renderer: Request raster in the current scope
    Renderer-->>View: Cache reference
    View->>View: Publish image
```

## Refresh, Rendering, and Cache

The workspace watcher observes saves to the current source. The system WebView renders the bundled Mermaid viewer and the thumbnail service renders offline previews. Source identity and revision determine the current result. [Rendering](../../../../src/framework/rendering/renderer.go)
