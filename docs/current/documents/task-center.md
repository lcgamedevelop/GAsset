# Live Task Center

Open **Task Center** beside the size control in Files or with the Task Center shortcut. The table lists work active on the desktop host and connected resource servers. Each row shows the task, workspace or target, phase, progress, elapsed time, and available action. Progress uses a count or percentage when a total is available. A spinner indicates an unknown total. [Artboards](../design/47-live-task-center.uipreview) · [Class diagram](../class-diagrams/task-center.mmd) · [Keyboard shortcuts](keyboard-shortcuts.md)

## Work and Results

Index scans and folder measurements, extension options, thumbnail rendering and maintenance, file changes, import, export, transfer, and synchronization report work through the host runtime. Open or close the table at any point during an attempt. The worker continues with its original workspace and target. **Cancel task** and **Pause** request the action supported by that worker. The row stays visible until the worker exits.

Completed, failed, and cancelled attempts release their table rows. The catalog retains indexed data, and the filter and thumbnail services retain their prepared caches. Files keeps operation receipts and undo. The export view reports the saved file or error. Use **Retry loading extensions** in Filter after a failed or cancelled preparation. In remote Files, open **Sync → Sync and recovery** to review a saved comparison, resume paused work, or discard an interrupted transfer. [Extension filters](file-extension-filters.md#local-preparation) · [Remote Files](building.md#headless-mcp)

## Runtime and MCP

The host owns one in-memory registry. A service registers an attempt when it admits work, updates its phase and progress, and finishes it when the work stops. The record carries the workspace ID and session generation. A new attempt receives a fresh ID. A batch or sync uses one row while the shared file service handles its constituent operations. The desktop reads snapshots on its window thread. A connected desktop collects server snapshots on a cancellable worker for each discovered connection.

| Host application tool | Input and result |
| --- | --- |
| `gasset.framework.task.list` | Pass an empty object. Returns `tasks`, ordered by start time, with `id`, `kind`, `scope`, optional `target`, `phase`, `started` in UTC, `done`, and the available `total`, `unit`, `control`, and `stopping`. |
| `gasset.framework.task.stop` | Pass `task_id` from the active list. Returns `requested` when the grant and attempt permit the offered `cancel` or `pause` action. Repeating an accepted request reaches the same attempt once. |

Full host administration can view host work. Account-owned work requires the original account and grant revision with access to its workspaces. Applying or pausing a synchronization requires a writable grant. The active list covers the visible work at the time of the request. Use the synchronization and file tools for durable results. Servers exposing earlier sync APIs provide active sync phases and scan counts. Use **Sync and recovery** on those servers for plan actions.

## Acceptance

Start several workloads with the table closed. Open it to check scope, phase, counts, percentages, and spinners. Close it during a synchronization and reopen it to check progress and elapsed time. Pause or cancel an eligible attempt and check that the row clears when the worker stops. After the last task finishes, check the idle state and read the catalog, cached options, export, or recovery result from its owner. [Desktop test](../../../src/app/desktop/tasks_test.go) · [Index test](../../../src/framework/library/session_tasks_test.go) · [Headless MCP test](../../../src/framework/automation/sync_plans_test.go)
Thumbnail renders show their queued and rendering phases on the host that performs the work. Identical source snapshots can share that row. The task returns one authorized target per observer. Cancel releases that caller's demand for the selected workspace. The renderer stops when its last demand leaves. Host administrators can set `all_demands: true` on `gasset.framework.task.stop` to cancel a shared render. A cache hit creates no rendering row. The preview replaces the pending state when its request completes. [Resource thumbnails](plugins/thumbnail-plugin.md#cache-and-scheduling)
