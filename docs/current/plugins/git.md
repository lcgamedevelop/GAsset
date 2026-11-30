# Git Plugin

Git shows registered repositories, diffs, history, and commits on the selected workspace's host. The desktop and MCP clients call the same commands, with a separately installed Git worker package. [Host MCP](../mcp-host.md) · [Feature map](../mindmaps/overview.mmd) · [Plugin artboards](../design/20-git-plugin.uipreview) · [Registration artboards](../design/31-git-project-registration.uipreview)

## Projects and Workspace Scope

Git Projects opens the active workspace's saved registrations on the local computer or the selected resource server. Opening a registered repository selects it in the current logical view. Unavailable entries stay visible and can be retried or unregistered. The workspace's SQLite catalog stores its registered repositories.

### Add from the Project Page

Choose **Add to Git projects** in Git Projects. The dialog scans each mounted directory for Git worktrees, including nested worktrees. It lists each worktree once with its name and path. Rows marked **Already added** are disabled. Choose any available repositories and click **Add** to register the selection together. **Cancel**, close, and Esc leave the registry unchanged before confirmation. The project list refreshes after a successful addition.

The scan works directly on physical workspace directories, skips Git metadata directories and symlinked entries, and resolves overlapping mounts to the deepest matching root. The dialog reports unreadable directories and allows selection from the accessible results. A failed scan or write can be retried with **Scan again**. Selections that are still available stay checked. Hiding Git Projects cancels its pending scan.

The **Add to Git projects** action on a Files folder inspects that folder's containing worktree and offers a single confirmation. A resource server without the discovery and batch tools continues to use its current remote folder for the Git Projects action. [Registration artboards](../design/31-git-project-registration.uipreview)

## Repository Details

The toolbar starts with the back arrow and **Git Projects**, which returns to the list. It also shows the repository name, branch, Refresh, and Commit. Switch between **File changes** and **Commit history** in the same repository. Drag the divider between the framed list and diff. [Workspace layout](../workspace-ui-style.md)

- **File changes** separates unstaged and staged additions, modifications, deletions, and renames. Stage or unstage. Compare index → worktree or HEAD → index according to group.
- **Commit history** starts at **Current branch** or **Current HEAD** for a detached checkout. Open **History branch** to choose **All branches** or an exact local or remote-tracking branch. The repository header shows the actual checkout. Filtering history leaves the checkout in place. The **Graph** column connects parents, forks, and merges beside their commit rows. Branch names appear beside the subject at the commit they point to. At narrower widths, open the overflow count to read the full names. Select a commit to see changed files, then a file for its first-parent diff. An unborn branch has empty history. [Artboards](../design/51-git-history-branches.uipreview) · [Class diagram](../class-diagrams/git-history-branches.mmd)
- **Changed files** shows the selected commit's files. **List** displays one row per full relative path. **Tree** groups the same rows into expandable folders. Switching modes keeps the file selection and its open diff, and entering Tree reveals the selected path. Choose a folder's disclosure control or use the tree's keyboard controls to expand it. A failed refresh keeps the last successful rows for that commit. [Artboards](../design/52-git-commit-file-views.uipreview) · [Class diagram](../class-diagrams/git-commit-file-views.mmd)
- **Visual** shows supported artboards, class diagrams, and images side by side. Pan and zoom the linked pictures. Use **Text** for the same source pair where available. [Resource comparison](../git-resource-comparison.md)
- **Commit** shows branch and actual staged files. Disable when staging or message is empty or commit is running. Cancel before submission. On branch or stage change, retain the message and offer staged diff. Reconfirm a new snapshot. Git failure retains the message and shows the cause. Success refreshes changes and history.

With `core.symlinks=false`, File changes and `gasset.git.status` treat a regular link placeholder as unchanged when its bytes match the indexed symbolic link target. Editing or deleting the placeholder appears under unstaged changes. A staged link update remains in the staged list.

## Operations

Workspace grants publish registration inspection, locate, status, history, commit-file, and diff tools while Git is active. Give `inspect_directory` a `root_id` and `relative_path`. Pass the candidate's `root_id`, `relative_path`, `identity`, `provider_generation`, and `workspace_generation` as `expected` to `register_repository`. A workspace write grant enables registration and removal. `select_repository` uses a `view_session_id` for independent navigation. The text `diff` response returns `before`, `after`, and the binary flag. Resource comparisons use the same baseline selection and publish both snapshot descriptors. [Comparison tools](../git-resource-comparison.md#mcp)

`gasset.git.discover_repositories` is available on read grants. It returns `repositories` with `registered` flags, `unreadable_directories` for the current page, and optional `next`. Pass `next` as `after` until it is absent, including after empty pages. The cursor is tied to the current provider and workspace generations. Repeated discovery reflects changes to the mounted directories and the registry.

`gasset.git.register_repositories` requires a write grant. Pass an `expected` array of selected worktrees using the same fields as the single-repository confirmation. The encoded input may be up to 192 KiB. The server revalidates the entire selection and writes one registry revision. The result reports the number of distinct worktrees `registered` and the number `added` by this call. Retrying a successful selection keeps its existing registration IDs.

### Branch history

Commit history loads up to 40 rows at a time. Choose **Load older commits** or scroll near the end of the loaded rows. The graph continues across page boundaries and keeps the selected commit and file comparison. If an older page fails, retry at the same position. A changed reference snapshot restarts paging. When the selected branch is removed, history returns to the current checkout. A shallow boundary ends its graph path. If the first parent is unavailable, the selected comparison reports the problem.

`gasset.git.branches` and `gasset.git.history` are read operations on a registered repository. Pass `repo_id`, an optional `limit` of 1 to 100, and the `cursor` returned by the preceding page. Both default to 40 rows. An empty cursor ends the results. The branch catalog returns local and remote-tracking `ref`, `name`, `kind`, and `tip_oid`, plus the checkout state, checked-out reference and HEAD OID when present, and a catalog `revision`.

For branch-aware history, pass `ref` as `HEAD`, `all`, or a full reference from the branch catalog. All branches includes the ancestry of concrete local and remote-tracking refs. A detached HEAD can be read with `HEAD`. Commits are ordered with children before their parents and ties broken by committer time and OID. Join branch tips to commit `oid` where the history `branch_revision` matches the catalog `revision`. History includes its own `revision`, parent OIDs, and shallow markers. A cursor from a changed checkout, ref set, ancestry boundary, or filter returns `version_conflict`. An exact ref that disappears yields `branch_missing` on a fresh request.

The branch-aware traversal accepts up to 100,000 reachable commits and 400,000 parent links. A bounded branch catalog accepts up to 100,000 refs and 16 MiB of ref names and display names. Encoded results may end a page early to fit the worker frame. An oversized record or traversal returns `history_limit`. Choose a narrower branch or open the plain current history. Omitting `ref` preserves the original HEAD history order, cursor format, and commit fields, including Go's `hash` and `date` fields. Servers and Git workers lacking the optional branch capability expose the original current history view.

The Changed files panel uses the existing `gasset.git.commit_files` response and comparison tools. It displays up to 500 records. Legacy records with a rename-style path caption are displayed intact at the top level in Tree and retain their original comparison input.

Stage and Unstage apply to the selected file. Commit opens the staged table and asks for a message and explicit confirmation. An index or HEAD change invalidates that review and keeps the message. Review staged diff opens the changed selection before preparing a fresh confirmation. The Git executable on the host's PATH applies the local index updates and commits, including configured hooks and signing.

The workspace `prepare_commit` tool takes `repo_id` and returns the staged paths, conflict state, and an opaque `revision` bound to the workspace and Git generations. Writable workspace grants expose `stage` and `unstage` with `repo_id` and a literal, repository-relative `path`. `commit` takes `repo_id`, the reviewed revision, a nonblank `message` of at most 8,192 bytes, and a stable `request_id`. Its receipt records the outcome, previous HEAD, and observed commit ID. Use **Check Receipt** or `gasset.framework.operation.get` at the original host after disconnection. The desktop remembers the most recent request for each repository on that host and account. Compare partial or unknown outcomes with current status before retrying. [Git commit outcomes](../mcp-host.md#git-commit-outcomes)

## Acceptance

Register a repository from Files. In Git Projects, cancel a selection and confirm the registry stays unchanged. Then select repositories from two mounted directories, including a nested worktree, and add them together. Verify worktree identity, diff selection, paged history, stage and unstage, and review the exact staged revision before committing. Exercise the same operations from a workspace MCP grant. [Git project tools](../../../src/plugins/builtin/gitproject/tools.go) · [Git artboard](../design/20-git-plugin.uipreview)
