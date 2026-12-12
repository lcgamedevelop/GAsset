# Version Control

Version Control lists registered Git and SVN working copies in the selected local or remote workspace. Each row shows the backend and the working-copy location. Both backends use the same project page, File changes and Commit history tabs, and Text and Visual comparison pane. [Git operations](git.md) · [Artboards](../../design/54-version-control.uipreview) · [Class diagram](../../class-diagrams/version-control.mmd)

## Register and Open Projects

Choose **Add projects** to scan the mounted directories. You can also choose **Add projects** from a Files folder menu to inspect its containing working copies. Select the working copies to register and confirm. Existing registrations retain their project IDs. When one backend fails, the dialog shows findings from the other and keeps failed registrations selected for retry. An unavailable registered project offers **Retry** and, with a write grant, **Remove registration**. Removing the registration leaves the working copy on disk.

An opened project refreshes its status in the background. Use the back arrow to return to Version Control. A read grant exposes status, history, and differences. The desktop offers write actions when the workspace and backend advertise them.

## Subversion

Install the Subversion command-line client on the host that owns the working copy. The native fixture targets the 1.14 series. GAsset uses the service account's executable search path, SVN authentication, and trust settings. A local `file://` repository must be in a mounted directory. Network repositories use `svn://`, `svn+ssh://`, HTTP, or HTTPS. SVN command failures are shown in the corresponding project. [Subversion work cycle](https://svnbook.red-bean.com/en/1.8/svn.tour.cycle.html)

- **File changes** compares the working copy with each path's base. Directory property changes appear as text. Unversioned paths offer **Add**. Adding a directory schedules the directory itself and reveals unversioned descendants for separate Add.
- **Review and commit** uses the checked paths from File changes and the draft in the footer. The review shows the actual repository URL and exact targets. Use **Include subtree** to explicitly review a native directory operation that affects its descendants. Separately switched descendants, file and directory externals, missing paths, and conflicts are ineligible. Review scheduled replacements with the SVN client because they can replace a file or an entire directory. Other eligible paths can be committed while a conflict remains. A changed target after review requires a fresh review.
- **Update working copy** applies repository changes at the current location and reports conflicts separately from the command result. **Switch working copy** offers a confirmed destination in the same conventional layout when the versioned working copy is clean and has no separately switched descendants. Both operations preserve existing externals and use SVN's native conflict handling. Resolve conflicts in the working copy and wait for its status to refresh.
- **Commit history** uses **History location** to select the current location, trunk, a branch, or a tag in the same recognized layout. Locations use numeric revision paging and stop at the copy boundary. Select a revision, then a changed path in List or Tree. The History location filter keeps the working copy in place. A historical copy shows its source when it is in the same authorized scope.

The header shows a uniform working revision if one is observed, **Mixed revisions** when paths have different base revisions, or incomplete information if the scan reaches its limit. A successful submission shows the accepted revision. A later status error is shown independently. **Check receipt** reads the outcome of the original request. If the outcome is unknown, inspect the repository history before starting a new review. [Commit behavior](https://svnbook.red-bean.com/en/1.8/svn.ref.svn.c.commit.html) · [History behavior](https://svnbook.red-bean.com/en/1.8/svn.ref.svn.c.log.html)

## Workspace MCP

The desktop and headless host use the same workspace handlers. Use `tools/list` on the selected workspace grant. Git callers keep the `gasset.git.*` tools. SVN tools use `gasset.svn.*`. The package retains the provider ID `git`; Git and SVN registry documents use the same codec and preserve independent project IDs. A Git-only host or package uses its advertised capabilities.

| SVN suffix | Parameters and result |
| --- | --- |
| `inspect_directory` | `root_id`, `relative_path`. Returns the containing working copy and its mount, project identity, and owner generations. |
| `discover_repositories` | Optional `after` cursor. Returns candidates, `unreadable_directories`, and optional `next`. Continue until `next` is absent. |
| `list_repositories`, `locate_repository`, `select_repository` | List accepts an optional `view_session_id`. Locate accepts `repo_id`. Select takes both and changes the logical view selection. |
| `register_repository`, `register_repositories`, `unregister_repository` | Use the confirmed inspection fields as `expected` for a single registration or an array for a batch. Single registration also takes `root_id` and `relative_path`. Remove by `repo_id`. These tools require write access. |
| `status`, `scopes` | Take `repo_id`. Status is local and returns changes, revision state, `can_switch`, and an opaque `status_revision`. Scopes returns available repository locations with stable IDs for the current working copy. |
| `history` | Pass `repo_id`, optional `scope_id`, `cursor`, and `limit` from 1 to 100, default 40. Continue with the returned cursor under the same scope. An expired revision or generation requires a new first page. |
| `commit_files`, `diff`, `compare` | Pass `repo_id`, a decimal string `revision` for history, and optional `scope_id`. Diff and Compare also take `path`, relative to the working-copy or history location root. With revision omitted they compare local changes. Compare accepts optional `dark`. Use `read_comparison` with `repo_id`, `preview_id`, `side`, and byte `offset` to fetch a bounded PNG chunk. |
| `prepare_commit` | Takes `repo_id` and `targets` containing working-copy-relative `path` and optional `subtree`. Returns the reviewed `revision` token, destination, and affected paths. |
| `commit` | Requires write access. Pass `repo_id`, the same `targets`, the review `revision`, a nonblank UTF-8 `message` of up to 8192 bytes, and `request_id`. Returns an accepted SVN revision or the recorded command outcome. |
| `add`, `update`, `switch` | Require write access and take `repo_id`, current `status_revision`, and `request_id`. Add takes one `path`; Switch takes the desired `scope_id`. Results include the operation outcome and any conflicts or refresh error. |

Commit takes up to 256 targets and the host and native process enforce path, argument, and output budgets. The workspace confirms each selected path's effective repository location and rechecks the reviewed bases, properties, and contents immediately before launch. Mutations run under the existing source-write guard. A caller can use `gasset.framework.operation.get` with the same `request_id` on the original host and workspace to recover a recorded outcome. IDs use 1–96 ASCII letters, digits, underscores, or hyphens. For the same live owner, an identical retry retrieves the record, and changed input returns `request_conflict`. [MCP host and receipts](../mcp-host.md#git-commit-outcomes)
