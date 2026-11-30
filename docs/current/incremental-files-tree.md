# Incremental Files Tree Updates

Use **Files → Layout → Tree** in a mounted local workspace. The tree updates affected rows after filesystem changes within the watched scope. A move updates the source and destination folders. The current sort, search, extension filters, and hidden-file policy apply to each affected sibling list. A displayed folder's metadata updates with its committed catalog data. [Issue #49](https://github.com/lcgamedevelop/GAsset/issues/49)

## Behavior

- A surviving mounted path keeps its selection, disclosure state, and native scroll position. Removing the selected item clears its selection. If the scroll anchor is removed, the tree uses a nearby surviving row. If the current browse directory is removed, Files navigates to the closest valid ancestor on the same mount.
- Changes inside a collapsed or offscreen branch update the catalog. A cached branch keeps a dirty marker until its children are needed. Open the branch or scroll to it to read its current list. An offscreen row can require a current sibling list when its new sort position may enter the viewport.
- A pending read keeps the last accepted branch rows when available. A dirty row is checked before file actions. A failed first expansion exits loading. Reopening, refreshing, or receiving a newer directory change can retry the branch. The status surface reports faults for displayed work.
- Initial tree loads can show scan progress. A ready Tree uses individual branch loads while applying ordinary watch changes.

[Tree action path artboard](design/41-incremental-files-tree.uipreview) · [Class diagram](class-diagrams/incremental-files-tree.mmd) · [Files pane layout](workspace-ui-style.md)

## Catalog and Desktop

`Session.watch` uses MyGo's directory hints and coalesces a watcher batch before waking the existing scan worker. The catalog compares staged rows and committed folder summaries inside the publication transaction. It preserves unreadable subtrees, records committed access changes, and skips transient pending markers. The session publishes mounted paths, affected sort fields, and scoped live, failure, or recovery markers with the session generation and revision. A batch exceeding 512 change records uses mount revalidation. [Workspace watcher](../../src/framework/library/session.go) · [Scoped changes](../../src/framework/library/catalog_changes.go)

The desktop subscribes when it obtains the workspace session, including sessions first opened through MCP. A coalesced main-thread dispatch records dirty scopes and checks the last layout of each rendered outline. Loaded sibling lists and path-keyed metadata remain with the pane. The desktop reads demanded lists with `BrowseReferences` and affected metadata with the catalog. Branch and metadata tickets check the pane query, session, and newer scoped work before applying a visible result through `Window.Update`. [Desktop dispatch and reads](../../src/app/desktop/tree_refresh.go)

The native outline rebuilds its projected keys when an open branch's membership or sibling order changes. MyGo virtualizes the row cells and follows stable keys. The desktop locates saved keys for displacements beyond the native lookup range. [Outline state](../../src/app/desktop/outline_state.go)

A root hint can represent an ordinary root change or a watcher overflow. Indexed deltas give the affected paths and a live scope revalidates relevant mounted browse data. Hidden browsing reads hard-ignored subtrees such as `.git` on demand. Details, Icons, Columns, Git, and document views use their existing refresh paths. The headless and remote File tools read the same catalog and retain their request and result contracts. [MCP host](mcp-host.md)

## Verification

- Move a file between an open and a collapsed branch. Verify the source and destination data, sorted rows, and retained selection. Open the destination and check its current children.
- Make a change in an expanded branch below the viewport. Scroll into it and check the updated rows. Force a large row displacement and check selection and scroll anchoring.
- Check folder size deltas after rescan, stale worker rejection, and recovery to a surviving mounted ancestor when the current folder is removed.
- Run the Windows tests and hidden package checks described in the acceptance guide. [Catalog tests](../../src/framework/library/catalog_test.go) · [Native outline tests](../../src/app/desktop/tree_refresh_test.go) · [Testing](testing.md)
