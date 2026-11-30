# Files and Git Workspace Layout

Files and Git use the compact controls, insets, table edges, and selection colors of the document plugin pages. The artboards show sample workspace data in the Graphite Dark palette. [Document history](document-history.md) · [Artboards](design/35-workspace-ui-style.uipreview)

## Layout

| Surface | Presentation | Existing interaction |
| --- | --- | --- |
| Files | The path and tools form the first row of each pane. The results surface uses the inset frame and gives table views a compact header. Columns shows one folder level per column. | Each pane owns its navigation, search, filters, Details, Icons, Tree and Columns, info, sorting, selection, split actions, context menus, and file drops. Task Center stays by Size in the pane footer. |
| Git Projects | The header identifies Git and the workspace. Add and Refresh sit on the right. Project rows align name and root inside the same table frame. | Click a project name to open it. Add opens the existing registration dialog with path, picker, and folder drop. An unavailable row keeps Retry and the project menu. |
| Git Repository | The visible Git Projects back button precedes repository context. The active repository refreshes automatically in both tabs. The commit form sits below the file sections in File changes. Compact tabs lead into the changes or history list beside the existing diff. | Return to Git Projects, select changed files and commits, stage or unstage, review the staged snapshot, and confirm a local commit. Commit history retains its Load More action and file drill-down. |

## Presentation and State

The local Files workspace and Git pages use an 8 px outer inset, thin dividers, and the application palette. Native controls preserve their keyboard scope and scrollable regions. Git Projects highlight the selected registration across the row and dim unavailable names and paths. Files retains its file-type icons and column settings. Default columns expand to use spare width.

Files keeps the toolbar attached to each pane. Pane controls follow the available width, including the toolbar collapse and context menus. Git uses a resizable split and a nested commit history split. The diff panel identifies the selected file and the two snapshots in comparison order. Registration, file operations, and Git commit confirmation retain their dialogs and feedback.

The workspace measures usable content after applying insets. A short terminal split reduces vertical insets, gaps, and table header height. In a short Git repository view, tabs and the stage action use the toolbar, and the two snapshot names share the file header. Narrow Git headers shorten repository or workspace context and can wrap their actions. The Files Pane menu also exposes Task Center.

The local Files branch in `Desktop.content` passes the post-inset dimensions to `renderFilePanes`. Private presentation helpers style native result frames and tables. The visible Git Projects button retains its arrow and accessible Back to Git projects label and calls `loadGitProjects`.

[Files controls](ui-bindings.md#file-pane-toolbar) · [Git operations](plugins/git.md) · [Terminal layout](workspace-terminal.md) · [Class diagram](class-diagrams/workspace-ui-style.mmd)

## Acceptance

- Open Files and Git Projects from the sidebar. The Files path toolbar starts at the top of the content. Compare aligned insets, table headers, and selected and unavailable rows with the document history page.
- In Files, use each layout, path editing, search, filtering, sorting, the inspector, and the footer controls. Open a graphic document and return to the same pane. Resize and switch panes and check their commands still apply to the pane that owns them.
- In Git, add and open a repository, retry an unavailable registration, and click the visible Git Projects button to return to projects. Inspect unstaged and staged diffs, select a historical commit and file, load older commits, and review before committing.
- Check localized labels, larger text, narrow panes, and both terminal layouts at their minimum editor sizes. Keep operation errors and cancellation at the existing entry points.
