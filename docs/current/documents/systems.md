# Shared Services and MCP

## Workspaces and Sessions

The [workspace store](../../../src/framework/library/workspaces.go) saves named registrations, mounts, sort, presentation, and file panes. The [host runtime](../../../src/framework/host/runtime.go) opens one session for each workspace and owns its lifecycle. Sessions watch mounted roots and maintain catalog state. Catalog paths are scoped to workspace IDs. Workspace close withdraws new activity, cancels workers, and drains the saved session.

## Workspace Close and Lifecycle Tasks

Desktop navigation and file-pane closure can cancel view work without removing the workspace registration. Removing a workspace drains its session and removes the registration. Source directories remain available. Host shutdown stops admission before releasing the workspace and provider scopes. [Architecture](architecture.md) · [Window close](window-close.md)

Service owners report active work, progress, and available controls through the host task registry. Workers release their rows on exit and keep results with their owning services. [Live Task Center](task-center.md)

## MCP

The automation server registers typed host and workspace tools. Use `tools/list` to discover available operations. Calls use IDs and revisions from the current grant. Desktop local automation can expose actions that need the focused view. The headless listener can register and open workspaces on demand. [Automation server](../../../src/framework/automation/server.go) · [MCP host and CLI](mcp-host.md)

| Area | Tools and entry |
| --- | --- |
| Workspace and catalog | `workspace`, `list_assets`, `resolve_folder`, and `suggest_folders`. Local automation also has `browse_files` and `list_file_extensions`. [Extension filters](file-extension-filters.md#workspace-mcp) |
| File operations | `file_action`, `file_undo`, `file_retry`, and operation and recovery history on a writable grant |
| Preferences | `get_sort`, writable `set_sort`, and scoped ignore and cache tools |
| Providers | `providers`, `provider_details`, `gasset.framework.catalog`, and provider management on an administration grant |
| Git and logical views | `gasset.git.*`, `gasset.framework.view.*`, and `gasset.framework.operation.get` in a workspace scope |
| Resource comparisons | `gasset.git.compare` and `gasset.git.read_comparison` with revision-bound source and provider presentations. [Comparison tools](git-resource-comparison.md#mcp) |
| Remote | Server discovery, workspace and directory browsing, transfer begin, bounded chunks, commit, and cancel |
| Live tasks | `gasset.framework.task.list` and `gasset.framework.task.stop` on the host application grant |
| Documents | Read and edit actions owned by UI Preview, Class Diagrams, and Mind Maps. Viewer state and export use the live desktop scope |

Tools use the current workspace generation and mounted roots. Changed lookup context invalidates old pages and requests. Provider capabilities publish and retire with their package scope. [File and recovery schemas](filesystem.md#file-changes-and-recovery) · [Remote setup](building.md#headless-mcp) · [Plugin boundaries](plugin-boundaries.md)
