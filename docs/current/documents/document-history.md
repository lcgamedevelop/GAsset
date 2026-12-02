# Document History

Mind Maps, Class Diagrams, and UI Preview each open a history for the current pane's workspace. The table shows Name, Folder, Last Opened, and Status, with the most recent successful open first. Select an available row and press Enter or double-click it. Missing and unavailable rows stay visible with muted text and cannot open. A file restored to its original mounted path can open again once indexed.

**Settings → Documents and thumbnails → Document history** has an independent display count and Save button for each document plugin. It defaults to 100 and accepts 1–1000. Choose **Save** to apply the limit across workspaces. The visible rows include missing ones. Decreasing the count keeps the stored records. [Settings](settings.md) · [Artboards](../design/33-document-history.uipreview)

Files uses the same type icons in Details, Icons, and Tree as the plugin sidebar and history. Open a recognized standalone document with double-click, the Open shortcut, or the item menu. **Back to Files** restores the source workspace, pane, directory, layout, and selection. A history row opens the same viewer with a Back button for that plugin's history. **Browse Folders** opens the existing mount browser and its search and thumbnail modes. Its **History** button returns to the recent list. Markdown uses its existing Open in Class Diagrams or Open in Mind Maps action in Files. When the block chooser is visible, viewer Back returns to the chooser first. [Keyboard shortcuts](keyboard-shortcuts.md#previews)

All three viewers replace the right-side workspace content and keep the plugin and workspace sidebar visible. The selected sidebar entry follows the opening page. Diagram toolbar controls wrap as the workspace content narrows.

When switching between Files and the document plugins, the application restores each entry's last page in its own workspace pane. Files keeps its directory, selection, and search. Each document plugin keeps its history or folder page and any document or Markdown block chooser open from that entry. A restored viewer keeps the previous zoom and position, Source panel, and selected UI Preview screen when available. Back and Esc close the current layer, so a later switch returns to the page reached after Back. [Viewer artboards](../design/33-document-history.uipreview)

## Persistence

The workspace catalog records each explicit full-view open when the current rendered scene becomes ready without a diagnostic. Quick Look, thumbnails, reloads, screen selection, and unsuccessful opens do not add or reorder entries. Reopening the same mounted source updates its timestamp. For a Markdown source, the same-revision last-opened block can reopen directly. A changed source opens its current block or chooser.

The key uses the provider, mounted root ID and bound path, and mount-relative file path. A file removed inside an accessible mount is missing. Inaccessible mounts and sources that are no longer indexed for the plugin are unavailable. This includes detached or rebound mounts and reclassified standalone diagrams. A new file with the same relative path under a rebound mount gets its own history entry. The provider's versioned settings file stores its application-wide display limit. [Class diagram](../class-diagrams/document-history.mmd)

Switching retains open views in memory for the current application session. Restoration reads the current source and verifies the workspace session, mount, and provider generation. A removed or unavailable document returns to its source page. A Markdown block that can no longer be identified returns to the current chooser. Restoring a previously successful viewer leaves its history timestamp unchanged.

## Local MCP

Use the `gasset.diagram.mindmap.`, `gasset.diagram.class.`, or `gasset.ui.preview.` prefix in desktop Local MCP. Tools follow the matching enabled built-in provider and granted workspace. Viewer actions require the active pane in that workspace.

| Suffix | Request and result |
| --- | --- |
| `history_list` | Returns the configured `limit` and newest `rows` with history `id`, mounted `root_id`, relative `path`, `opened_at`, and `state`. Markdown entries can include `block_id`. |
| `history_show` | Opens the matching plugin's history explicitly and returns `page: history`. |
| `history_open` | Pass the history `id` from that workspace and plugin while its history is active. Returns `presentation: full_window` for the viewer beside the sidebar or `presentation: pane` for the block chooser. The viewer reports source or render diagnostics. |
| `browse_folders` | Opens the matching folder browser explicitly and returns `page: folders`. Use the existing `directory_*` commands there. |
| `history_settings` | Returns the plugin's application-wide `limit` and settings `revision`. |
| `set_history_settings` | Requires an administration grant. Pass `limit` and the current `revision`. Returns the saved limit and revision. |

## Acceptance

Use a mounted workspace with one standalone file of each kind. Open each from Files and from its history. Check that opening a viewer preserves the current sidebar state. Use Back and Esc to check the source surface. Check the same glyph in the expanded sidebar and the three Files layouts. Reopen a valid file, delete it, and restore it. Check the history order, muted status, and recovery after indexing. Open a malformed document and check that its viewer diagnostics are visible. Check the history across a restart, another workspace, and a display count change. Use local MCP to check permissions, provider disablement, and the folder browser entry. [Workspace sidebar](workspace-sidebar-collapse.md)

Keep a different document or page open in each document plugin and switch among them and Files. Return to a prior workspace and check its focused pane. Check that zoom, position, and the Back destination follow the original document. Switch again after closing a viewer and check that its source page appears.
