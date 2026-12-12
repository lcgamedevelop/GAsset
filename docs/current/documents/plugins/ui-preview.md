# UI Preview

The `artboards` provider registers UI Preview and SVG. Its MyGo page shows recently opened canvases and can browse workspace files. The provider's MCP tools use the `gasset.ui.preview` prefix. [Provider source](../../../../src/plugins/builtin/artboard/tools.go)

## Text and Layout

Each UTF-8 file starts with `preview 1`. A `screen` has stable ID, title, design size, and canvas position. Indented elements carry type, ID, geometry, and style. Use JSON strings for names, text, and paths, including whitespace, Unicode, and escapes. Empty lines and full-line `#` comments are valid. Limits are 192 KiB, 64 screens, 1024 elements, and positive dimensions up to 16384 design pixels.

```text
preview 1
screen home "Main Menu" size=1920x1080 at=0,0
  image bg rect=0,0,1920,1080 src="assets/ui/home.png" fit=cover
  rect card rect=96,72,520,144 fill=#202530 radius=12
  icon folder rect=120,116,32,32 name=folder color=#FFFFFF
  text title rect=168,106,410,72 fontRole=medium fontSize=48 color=#FFFFFF value="Main Menu"

screen pause "Pause" size=1920x1080 at=1984,0
  image panel rect=640,260,640,560 src="assets/ui/pause.png" fit=contain
```

`at` positions screens on the canvas. `rect=x,y,width,height` uses screen-local design pixels from top left, positive right and down. Text order is back to front. The viewport transforms layout into window coordinates. Export uses design coordinates.

## Assets and Live Preview

- Resolve images, backgrounds, and fonts by workspace-relative path. Default to the canvas mount, with `root` for image override and `fontRoot` for font override. Validate through framework reads.
- Icon names include `folder` and bundled icon aliases such as `CUI_ICON_GLOBE`. Use `color` as needed. Text uses `fontRole=body|medium|mono` or `font="mount-relative/font.ttf"` and optional `fontRoot`. Explicit newlines lay out separate lines.
- Text centers vertically in its `rect`. Explicit lines that fit are centered as one block. A short rectangle keeps at least the first line and clips at its bounds. Horizontal `alignment` accepts `left`, `center`, and `right` and defaults to `left`.
- `fill` accepts RGB/RGBA hex. Default `opacity` is 1 and `radius` is 0. Images default to `fit=contain`. Text defaults to white. `fill` and `color` accept roles such as `role:surface`. Choose active, light, or dark for role-based boards. Exports pin palette and revision. Literal colors and media keep original values. [Theme roles](../ui-theme.md)
- Assets are PNG, JPEG, BMP, GIF stills, and single TTF or OTF fonts. Limit 16 MiB per asset, 8,847,360 source pixels per bitmap, and 2048 px on the longest preview texture side. Missing, inaccessible, or failed assets display their relative path.
- Set `slice=left,top,right,bottom` in source pixels to preserve image corners. The source must have a positive center. Use `sliceScale` to convert the source border sizes to design pixels. The default is one design pixel per source pixel. The sides and center stretch, and opposite borders shrink proportionally on an axis if the destination is too small. Slicing uses stretch fit.
- Use `tint=#RRGGBB` or `tint=#RRGGBBAA` to multiply the image color and opacity. Use `fontWeight=normal` or `fontWeight=bold` on text. Mounted font outlines use a synthetic stroke for bold. Mount the bold font itself to use its exact glyph outlines.

```text
  image panel rect=32,32,880,480 src="Unity/Assets/UI/Panel.png" slice=23,23,23,23 sliceScale=0.869565
  image shadow rect=24,24,896,496 src="Unity/Assets/UI/Glow.png" tint=#00000080
```

The Go parser resolves assets within mounted roots. The WebView renders the prepared scene and shares its font, icon, and layout definitions with export.

## Browsing and Viewing

**UI Preview** opens its recent history beside the workspace sidebar. Choose **Browse Folders** to enter the folder browser. A single mounted folder opens directly. With multiple mounts, choose a folder or search across mounts from the picker. Use the breadcrumbs to move to the mount or an ancestor. Regular browsing shows direct child directories and lowercase `.uipreview` files, following the retained extension matching. Hidden, ignored, and linked rows are excluded. **Find by name or path** searches descendants and matches file extensions case-insensitively. Clear search or use Back to restore the previous folder. [Document history](../document-history.md)

**Details** shows the shared file columns and sizes. Search replaces Type with Location. **Thumbnails** shows the first screen in the active application palette. Double-click or press Enter to open a selected row. The viewer uses the originating folder or search order for the target arrows, continuing to later pages as needed. Back restores that location, row and display mode.

The local grant exposes the shared `directory_state`, `directory_navigate`, `directory_search`, `directory_mode`, `directory_item`, and `directory_retry` commands in the folder browser. Use `browse_folders` to open it. Use the current row ID from `directory_state` to act on a result. The view can read its originating browser state while a canvas is open. Return to the browser before changing its location or mode. [Directory commands](../ui-bindings.md#diagram-and-preview-browsers) · [History MCP tools](../document-history.md#local-mcp)

The Go viewer reloads `.uipreview` source after workspace indexing observes a save. It keeps the current screen and viewport when that screen ID still exists. A malformed source shows the first line and column diagnostic while retaining the displayed canvas.

Opening a canvas in the desktop shows its layout beside the workspace sidebar. Screen titles retain the 12-point Inter body font and a fixed gap above their screen as the canvas zooms. The live preview adds room between vertically stacked screens when their saved spacing is too small for the titles. Exports use the saved `at` coordinates. The selected screen has a one-point outline. Click a screen to select it at the current zoom. Select it in **All screens** to fit its design box. Other screens stay on the canvas for panning. Choose **All screens** to fit the whole canvas. Wheel zooms at the pointer, and the zoom slider and Fit use the same viewport. Resizing the canvas keeps the magnification and centered content.

A canvas opened from the browser shows its filename and the original target arrows. The arrows move to adjacent UI Preview files in the current list. Left and Right do the same when the canvas has keyboard focus. Back restores the browser and its selection. A directly opened canvas shows **Choose canvas** in the toolbar. Its selector lists up to 40 indexed canvases per page in case-insensitive relative path order. Paths repeated on the same page include their mounted root ID. **Previous** and **Next** change the list page and preserve the open canvas, screen selection, and viewport. Selecting a different canvas fits all of its screens.

Open **Current palette** to choose the active application palette, Light, or Dark. Light and Dark use the application's configured profile for that mode, including migrated user palettes. That choice applies to role-based elements inside the artboards. The canvas background, screen titles, and selection outline follow the application appearance. The originating pane keeps the palette choice when you go back or open another canvas. [Appearance and palettes](../ui-theme.md)

## MCP Tools and Rendered Export

The desktop grant exposes `view_state`, `select_canvas`, `browse_canvases`, `navigate_target`, `focus_screen`, `theme_mode`, `viewport`, `back`, and `export_image`. `view_state` reports the active canvas, its physical file revision, screen ID, palette choice, viewport offset, scale and size, and syntax diagnostics. Use `select_canvas(resource_id)` to open an indexed canvas. Alternatively pass the one-based selector position as a string `value`. Position `"0"` returns current state. `browse_canvases(direction)` accepts `first`, `previous`, or `next` and returns `items`, `has_previous`, and `has_next`. Paging with an expired continuation restarts at the first page. `navigate_target(direction)` returns `changed`, `resource_id`, and the available directions from the browser list.

Use an empty screen ID to focus all screens. To change the viewport, pass an `action` of `fit`, `zoom_in`, `zoom_out`, or `set_scale` with a positive `scale`. Use an `event` of `pan` with `dx` and `dy`, `wheel` with `x`, `y`, and `delta`, or `click` with `x` and `y`. Points use canvas-relative logical pixels. Use a `resize` event with positive `width` and `height` to report new logical dimensions. The operating system controls the window size. A stale optional `view_id` returns current state without applying the command.

Use **Export → PNG** to save the focused screen or the only screen. When a canvas has several screens, select one to enable the menu. MCP `export_image` also accepts an explicit `screen_id`. PNG keeps the screen's design scale and rounds fractional output extents up to whole pixels. Each side may be up to 16,384 pixels. Rasterization and file output use bounded strips. Export uses the viewer's palette by default. Set `theme_mode` to `active`, `light`, or `dark` to select a palette for that export. The result includes the chosen theme revision and actual PNG dimensions. An omitted `path` opens the native picker. Explicit absolute PNG paths require a writable grant and a destination inside a mounted folder. An existing file requires `replace_existing: true`.

Workspace MCP grants discover `gasset.ui.preview.list`, `gasset.ui.preview.read`, and `gasset.ui.preview.validate` while the built-in provider is enabled. `list` shares the selector's indexed inventory and accepts optional `root_id`, root-relative `directory`, case-insensitive path `query`, `cursor`, and a `limit` from 1 to 64, default 40. Pass a returned cursor to continue and restart at the first page if it expires. A file-write grant also exposes `gasset.ui.preview.replace`. Use the decimal string form of the asset ID returned by `list_assets` or the `resource_id` returned by `gasset.ui.preview.list`. The read result contains the exact source text, mounted root ID, relative path, screens, diagnostics, and an opaque `file_revision`. Replace carries the complete source text, the revision, and a `request_key` of 1 to 128 bytes. The result contains the resource ID, new revision, `operation_id`, and `undo_token`. Repeating the same request returns the saved receipt and revision after reopening the workspace. Use a new request key for each new edit. An invalid source, stale revision on a new request, or reused key with different input leaves the file intact.

Use `file_operation_history` to find the `replace` receipt. Pass its token to `file_undo` to restore the previous bytes while the published file still matches the recorded proof. The undo returns its own token for reversing that restoration. macOS and Linux filesystems that support atomic exchange keep the live path readable through a save or undo. Read the source again before beginning a new edit after undo. [File operations](../filesystem.md#file-changes-and-recovery)

Validation checks explicit image and font mount references. Missing assets can still be saved and appear as placeholders in the preview. Replacement writes the supplied text verbatim, including comments and line endings. Editing uses the source file or the MCP commands, and the native viewer consumes the published result.

Call `gasset.ui.preview.export_layout(resource_id)` to get versioned layout JSON from the indexed canvas. The read-only result includes `version`, `root_id`, `path`, `file_revision`, and `canvas.screens`. Each screen lists its layers in back-to-front order. Image layers carry `asset.path`, an optional `asset.root_id`, `fit`, optional `slice` borders and scale, and optional `tint`. Text layers carry content, size, alignment, color, and font. Color roles remain symbolic.

The export preserves references to the original mounted assets. Save or pass the JSON to the consumer and resolve each asset relative to its recorded mount. For a canvas that references images or fonts in a mounted Unity project, use those same project assets when authoring the engine layout.
