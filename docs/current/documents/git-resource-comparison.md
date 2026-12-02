# Git Resource Comparison

In **Git Projects**, open a repository and select a file in **File changes** or **Commit history**. Files supported by an active comparison provider open in **Visual**, with the earlier version on the left and the later version on the right. UI Preview artboards, Mermaid class diagrams, and images provide visual comparisons. Use **Text** to inspect the same captured source for an artboard or diagram. Plain text uses the regular source diff. Other binary files show their file summary. [Git workflow](plugins/git.md) · [Artboards](../design/48-git-resource-comparison.uipreview) · [Class diagram](../class-diagrams/git-resource-comparison.mmd)

Drag either picture to pan and use the mouse wheel, trackpad pinch, or zoom buttons to enlarge both sides. **Fit** centers both pictures in their available space. Returning to Visual keeps its position. The open repository refreshes its changed-file list automatically. An open staged or worktree visual comparison is captured again during background refresh at intervals of at least ten seconds. The view keeps its zoom and position across these updates.

| Selection | Left version | Right version |
| --- | --- | --- |
| Unstaged | Index | Worktree |
| Staged | HEAD | Index |
| Commit history | First parent | Selected commit |

An added or deleted file shows which version lacks the file. Empty files have their own captured state. A failed render or missing image reference reports its diagnostic on the affected side. Text remains available for readable source. When a comparison provider retires, Git withdraws its pictures and keeps the captured text or binary summary.

## Type Providers and Snapshots

A provider declares a capability with ID `compare`, an action name, and optional type IDs. Its action receives the SDK's `ComparisonRequest` with `before` and `after` descriptors. Each descriptor names the logical path, source revision, content identity, resolved type, size, and current state. The action returns `ComparisonPresentation.renderer` using a bundled renderer. A source type can rely on the default text diff by omitting a comparison capability. The shared registry matches type headers from captured bytes and dispatches under the active workspace and provider generation. [SDK comparison contract](../../../src/sdk/comparison.go) · [Plugin ownership](plugin-boundaries.md)

Git's worker captures the selected file and its version. Historical assets come from the selected commit tree and its first parent. For a renamed file, pass the destination path to compare. The first-parent snapshot uses the previous path and resolves relative references from that location. Index assets must match the exact captured index revision. Worktree files and referenced assets are checked during capture. UI Preview mount-relative references resolve within the registered repository for each side. Assets outside that repository or missing from that revision show a diagnostic. The bundled viewer renderer prepares diagrams and artboards. Images use the shared image decoder. [Worker snapshots](../../../src/plugins/gitworker/comparison.go) · [Shared comparison service](../../../src/framework/comparison/compare.go)

## MCP

Discover these tools in the current workspace using `tools/list`. Both are available with a read grant when the Git worker supports revision snapshots.

| Tool | Input and result |
| --- | --- |
| `gasset.git.compare` | Pass `repo_id`, repository-relative `path`, `baseline` of `worktree`, `staged`, or `commit`, and `oid` for a commit. Optional `dark` selects the dark artboard palette. Returns `before` and `after` source when available, `binary`, flags `visual` and `text`, descriptors `before_side` and `after_side`, diagnostics, and any `preview_id` and comparison provider generation. |
| `gasset.git.read_comparison` | Pass the same `repo_id`, `preview_id`, `side` of `before` or `after`, and `offset` starting at zero. Use the side's `preview_bytes` to determine availability. Returns up to 160 KiB of PNG data in base64 `data`, followed by the next byte offset `next` and the `done` flag. |

Each compared file can be up to 32 MiB. Text uses up to 72 KiB per side within the encoded response budget. Pictures fit a 1920-pixel edge and a 16 MiB encoded budget per side. Preview IDs are temporary, expire after two minutes, and are scoped to the workspace, repository, and provider activation. Rendering uses the shared request budget and can return captured source after a visual timeout. The existing `gasset.git.diff` remains available for legacy clients and Git workers. The provider catalog lists active comparison providers and generations in `comparison_providers`.

## Verification

Use four versions of one artboard and its referenced image across a parent commit, a selected commit, the index, and the worktree. Compare from all three Git entry points and confirm each image comes from the correct version. Switch between the rendered artboard or class diagram and its captured text, then wheel-zoom, drag, and reset with Fit. Exercise image comparison, text fallback, a missing side, a render error, and provider retirement. [Snapshot worker test](../../../src/plugins/gitworker/comparison_test.go)
