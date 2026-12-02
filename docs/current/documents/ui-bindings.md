# MyGo UI and Commands

## Bindings

MyGo builds the native interface from Go views. Build controls on the UI thread, store state with the window, and bind stable keys for focus and hit targets. File work and provider calls run on cancellable workers. Use `Window.Update` to publish results. Bundled WebView bindings resolve the current graphic document and scope its page, assets, export, and navigation. [Desktop](../../../src/app/desktop/desktop.go) · [Document bridge](../../../src/framework/documents/bridge.go)

## Layout and Interaction

The main window shows plugins above workspaces in the sidebar and the active workspace page beside it. The Plugins header button switches between Normal and Collapsed. Drag the section divider in either state to adjust the shared height. The leading plugin glyphs, workspace initials, and Settings icon stay in place while the width changes. Files supports independent pane location, selection, view mode, and focus. The file inspector can open from Details, Icons, Tree, and Columns. For most files, the Browsing and display settings page controls what double-click opens. Standalone class diagrams, mind maps, and UI Preview canvases open in the corresponding viewer on double-click or with the platform's Open shortcut. Back restores the original workspace, pane, directory, layout, and selection. Row and thumbnail sizes are shared across panes. [Workspace sidebar](workspace-sidebar-collapse.md) · [Document history](document-history.md) · [Keyboard shortcuts](keyboard-shortcuts.md)

The Files tree uses solid right and down triangles for collapsed and expanded folders. Each 12 px indicator sits in a fixed 16 px slot. Indentation grows by 16 px per level while the Name column has room for the disclosure, caption, and controls. Shaded 16 px folder icons show the open or closed state. A custom folder icon takes precedence when configured. Set **File table alignment** under **Settings → Files and workspaces → Browsing and display** to align headings and values in Details and Tree. [File Tree artboard](../design/04-file-views.uipreview) · [Files table alignment](file-table-alignment.md) · [Custom icons](icons.md)

Choose **Columns** to browse the current folder as the first column. Select a folder to open its contents on the right. Choose a different folder in an earlier column to replace the branch to its right. Back and Forward use the pane's path history. The newest column scrolls into view and horizontal scrolling brings earlier columns back. Empty folders show a column with an empty message. Search uses one results column and clearing search restores the folder trail. Columns is available as a default layout in Browsing and display. [File Views artboard](../design/04-file-views.uipreview) · [File pane ownership](../class-diagrams/file-panes.mmd)

For a supported local graphic file, press Space with its row selected or choose **Quick Look** from its item menu. **Previous** and **Next** use the pane's current directory results. **Open Viewer** opens the current preview in its viewer. Back returns to the originating Files pane. Once its scene is ready, the generic viewer offers **Export → PNG** for output dimensions or **Export → SVG** for the complete scene. In a narrow toolbar, use **More → Export** if needed. [Preview controls](../../../src/app/desktop/preview.go) · [Diagram viewer](plugins/diagram-plugins.md#browsing-and-viewing)

### File Pane Toolbar

Each pane's first row holds path, search, and tools, followed by the Pane menu with workspace name. The framed results follow the toolbar and any active completion, filters, or path feedback. Keep 8 px between path and search. Path flexes, prioritizes the last directory, and scrolls via horizontal wheel or Shift+wheel. Double-click path or use Cmd/Ctrl+L to edit. Completion supports Tab, Enter, and Esc. On navigation failure, keep content and allow return or retry. [Workspace layout](workspace-ui-style.md) · [Toolbar artboards](../design/32-file-pane-toolbar.uipreview) · [Feature map · File Panes](../mindmaps/overview.mmd)

The path editor uses the active pane's mounted roots for the path edit, the folder candidates, and the final open. Tab fills the first of up to five indexed folder candidates. Enter opens the typed folder. Escape restores the previous folder and clears the draft. The Browsing and display settings page controls Path completion. The workspace MCP tools `suggest_folders` and `resolve_folder` use the same session methods. They accept `path` and an optional `root` ID, required for relative paths. Results identify the root, the mount-relative path, and the native path.

| Pane width at default font, logical px | Controls |
| --- | --- |
| 660+ | Back, Forward, Up, path, search, filter, List, Icons, Tree, Columns, Pane |
| 460–659 | Navigation, path, short search, filter, layout menu, Pane |
| 176–459 | Path, search icon, filter, Pane |
| 144–175 | Last directory, search icon, filter, Pane |

Use item and empty-space context menus for file actions. Narrower panes or larger type move navigation and layout to the empty-space menu. At minimum width it also switches mounts or edits the path. Cmd/Ctrl+F focuses search or opens the popover. Esc closes it and refocuses the search icon. Outside clicks act on their target. The pane retains query and results and moves search focus when layout changes. Path completion and removable filter chips appear below the toolbar when active. [Extension filters](file-extension-filters.md)

Go Files uses the same pane navigation and layout actions from the toolbar and the empty-space context menu. The menu is at most 240 logical points wide, stays eight logical points from the window edges, and shows the file command icons. Its 32-point minimum command rows can grow for larger type. **Paste** stays enabled in a writable mounted folder. Choosing it with an empty file clipboard closes the menu without changing files. List and Tree sort through column headers. Icons and Columns offer a **Sort** submenu. Open **Navigation** for Back, Forward, and Up, and **Layout** for List, Icons, Tree, and Columns when those controls are tucked away.

The Go Files path keeps the current folder visible when the breadcrumb trail overflows. Scroll horizontally or use Shift+wheel to reach clickable ancestors. The mount button remains available at the start of the path control, while search, filter and the pane menu keep their space outside it.

The Normal sidebar footer places Settings, Terminal, and the host switcher together from the left inset. The host button shows a computer icon for Local or a cloud icon for the active resource server. It uses the full host name for its tooltip and accessible label. The menu lists the local workspaces under a single **Local** entry and the remote workspaces under their respective servers. It uses the same icons and marks the current host and workspace. The host control updates when a remote workspace finishes opening. [Server artboards](../design/14-servers.uipreview) · [Remote connections](building.md#headless-transfers)

The footer shows origin and summary at narrow widths. Task Center sits beside Size when both fit.

### File Information

In local Files, hover over an item in List, Icons, or Tree to see its name, type, size, and modification time. The card closes when the pointer leaves the item. **Settings → Files and workspaces → Browsing and display → File information on hover** is on by default. Turn it off to show an **Open Details** button inside the selected item's row or tile. [File information artboards](../design/09-file-inspectors.uipreview)

**Open Details** opens the existing inspector with its preview, metadata, path, and file actions. The list initially takes 77% of the available split. Drag the divider to resize it within the 420 px list and 230 px inspector minima. Narrowing a split returns to the file list. Choosing **Open Details** in a narrow pane opens the inspector in place and keeps the selection when it closes.

### Split File Panes

The right-side Pane menu switches the pane workspace or splits right or down, up to four panes. Multiple panes add Keep Only This Pane and Close Current Split. Switching keeps old content until ready and saves path, filters, and selection by session. Settings returns to the split. Closing releases that view while workspace and tasks follow their lifecycles.

The Go desktop saves the pane tree, preferred divider positions, focus, and each pane's mounted directory and list, grid, or tree mode after a change. The next launch restores those per-workspace values.

Drop on a folder row or empty list for that pane's current folder. Hover highlights the target and copy or move. Same-workspace drops use Internal Drag and Drop, with Alt or Ctrl toggling the action. Cross-local drops use target `file.import`. Conflicts ask, keep both, or skip per setting. Cut, copy, and paste share the file plugin's in-window clipboard.

Go Files exposes Copy and Cut on item rows, and Paste and Copy path on empty space. The focused list, icon grid, tree, current column, or empty folder accepts its file clipboard shortcuts. Search and path editors use their text clipboard. Clipboard transfers use the same destination and conflict flow as file drops. [File changes and recovery](filesystem.md#file-changes-and-recovery)

Select a range with Shift in the file results. The keyed selection and the keyboard cursor are separate. File commands and item menus resolve their target in the focused pane. F6 cycles the sidebar, active file panes, and an open terminal. [Keyboard shortcuts](keyboard-shortcuts.md)

### Workspace Plugin Views

Files, UI Preview, Class Diagrams, Mind Maps, and Git use the current workspace. Contributions belong to the active provider generation. The host removes withdrawn views and tools when a provider is disabled or removed. [Plugin packages](plugin-boundaries.md)

Files and the document plugins retain their last visited page when switching features or workspaces in the current application session. Selecting the active feature keeps that page. Back closes one document or chooser layer and restores its source. [Document history and switching](document-history.md)

### Diagram and Preview Browsers

Each of UI Preview, Class Diagrams, and Mind Maps lands on its recent history. **Browse Folders** opens that plugin's directory view. One mount opens directly and multiple mounts show roots. Double-click folders and use breadcrumbs. The toolbar provides History, Back, path, Find by Name or Path, Details, and Thumbnails. List shows name, type, size, and modified time. Both use file browsing sizes. Grid uses folder icons or artwork and can open items during thumbnail loading. [Feature map · Diagrams and UI Preview](../mindmaps/overview.mmd) · [Artboards](../design/03-tools.uipreview) · [History artboards](../design/33-document-history.uipreview)

Search includes descendants and spans mounts at root overview. UI Preview matches canvas names and relative paths. Results show their location and open the selected canvas. Diagram searches also match titles and open the specific block. Clear or Esc restores the original directory. Back restores layout, selection, and scroll. Retry reloads a failed directory.

Class Diagrams, Mind Maps, and UI Preview display their viewers in the workspace content area beside the plugin and workspace sidebar. Viewer navigation uses the current scope and exact source revision. Canvas controls include fit, zoom, pan, source or screen selection, and export when supported. Desktop MCP exposes view commands for the active workspace and provider. [Diagrams](plugins/diagram-plugins.md#mcp-read-and-write) · [UI Preview](plugins/ui-preview.md#mcp-tools-and-rendered-export)

## Settings

Settings fills the window with navigation on the left and controls on the right. Each category has one disclosure button that toggles its navigation rows and selects an overview of its child pages. The overview and child pages use the same controls and save handlers. Search menus filters the navigation tree. Search settings presents matching controls or a Locate action for a dedicated panel. Selecting a page preserves the content query for Back to results. Palette draft confirmation still applies when changing the active view. [Settings](settings.md) · [Feature map](../mindmaps/overview.mmd) · [Navigation artboards](../design/43-settings-navigation.uipreview)

Repeated Settings rows share stable information, status, and action columns. Actions use centered labels and keep their reserved positions as availability changes. At narrow widths, comparable rows move actions to a second line together. The navigation, settings pages, results, and provider panels keep text within their bounds using wrapping or single-line truncation. [Aligned Settings rows](settings.md#aligned-settings-rows) · [Layout artboards](../design/44-settings-row-columns.uipreview)

Settings searches page names, field labels, and descriptions in English and Simplified Chinese. Locate expands the category and scrolls the highlighted field into view. Back to results restores the query. Browsing and display and the Files footer share application-wide row heights from 24 to 40 px and icon sizes from 100 to 220 px. Changes preview in every pane, and the settings writer persists the latest value. Restoring a page or category requires confirmation.

- **General.** Choose startup feature, window close action, file layout, file open action, path completion, and file information on hover.
- **Appearance.** Change system following, theme, font size, number format, colors, and icon overrides.
The directory has six categories and eighteen pages. Application preferences contains General, Appearance and colors, Custom icons, and Keyboard shortcuts. Files and workspaces contains Browsing and display, File operations, Workspaces and folders, and Ignore rules. Documents and thumbnails contains Document history and Image thumbnails. Tools and connections contains Remote connections, Server settings, Automation and MCP, and Terminal. Performance and maintenance contains Cache and cleanup and Resource tasks. Plugins contains Installed plugins and Unity projects. [Full directory](settings.md#settings-directory)

Document history combines three provider counts with independent drafts and saves. Local-provider parameters are unavailable while a server is selected. Installed plugins retains packages without parameter pages. Add/edit connection forms use a cancelable dialog. [Settings artboards](../design/02-settings.uipreview)

The Settings content title, search field, and single restore action share a header row. The action restores defaults for the selected page or category. The icon before a changed property's editor restores that property. Owner changes are published through the window's normal update path, including from MCP. [Defaults and synchronization](settings.md#restore-defaults)

## Menus, Tasks, and Operations

MyGo supplies menus, focus, pointer and keyboard actions, and dialogs. The Files footer shows workspace activity and includes Task Center beside the size control. Task Center displays one live table of active work. Rows report phase, progress, and elapsed time, and offer supported actions. Filter offers retry for unsuccessful extension preparation. Remote Files keeps saved plans and resumable transfers under **Sync and recovery**. [Live Task Center](task-center.md) · [Prepared extension filters](file-extension-filters.md#local-preparation)

## Command Contract

Native menu items and MCP tools use shared current workspace handlers. Use `tools/list` for input and output schemas. [MCP](systems.md#mcp)
