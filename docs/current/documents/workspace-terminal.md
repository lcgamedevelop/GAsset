# Workspace Terminal

The main desktop window provides a local terminal from MyGo. Use the terminal button in the expanded sidebar footer to show or hide it. The terminal opens below the current page by default and shares the right workspace area. Drag the divider to resize the panes. Use the placement button in the terminal toolbar to switch between bottom and right. Each orientation remembers its split size in the current window. An open terminal follows the available workspace size when the sidebar is collapsed or expanded. [Workspace sidebar](workspace-sidebar-collapse.md)

The panel starts hidden. Showing it for the first time opens a session. The toolbar can add and close local shell and MCP sessions, with up to eight per window. Select a tab or use the session menu when tabs exceed the available width. **Hide Terminal** restores the full workspace layout and keeps sessions running. **Close Terminal Session** ends the selected session. Opening Settings covers the workspace until you return, and quitting releases all sessions.

Press **MCP** to run commands against the selected workspace and host. Use `tools` to discover workspace commands, `tools --host` for host commands, and `call` with the full tool ID and JSON arguments. Each tab owns its logical Files and Git view for the selected workspace. The tab supplies its view ID and the current revision when a Files command needs one. An explicit view ID and revision can target a particular session from an MCP client or separate command-line invocations. New calls follow workspace and site changes. In-flight results retain their original target. [MCP terminal commands](mcp-host.md#desktop-and-terminal) · [File view commands](mcp-host.md#logical-files-views-and-reviewed-paste)

## Settings

Open **Settings → Tools and connections → Terminal**. Existing sessions stay open when switching pages and workspaces. New sessions use the shell and directory settings at launch. A shell launch error is shown in its session. You can close that session and open another after changing settings.

| Setting | Effect |
| --- | --- |
| Default position | Places the panel below or to the right of the workspace page. The toolbar can override this position in the current window. |
| Shell | Launches the system default or the selected installed shell for each new session. |
| Start directory | Starts new sessions in the first mounted root or the user's home directory. Remote pages and windows without a local workspace start a local shell in the home directory. |
| Color scheme | Applies the MyGo light or dark colors immediately. Follow Window tracks the window's appearance. |
| Font family and size | Applies the monospace typeface and font size immediately. Larger text in device-independent pixels fits fewer rows and columns. |
| Line height and column width | Scales the font's standard grid dimensions. Higher percentages add space and fit fewer lines or columns. |
| Scroll speed | Scales wheel and touchpad scrolling. Higher percentages move farther with the same input. |
| Copy on selection | Copies selected terminal text when the selection finishes. |
| Cursor shape and blink | Sets the initial cursor for new sessions. |
| Scrollback limit | Sets the retained output in MiB for each new session. Increasing the limit keeps more history and can consume more memory. Zero disables scrollback. |

## Ownership

The desktop window owns the sessions. The same right pane renders Files, Git, remote browsing, and graphic documents before and after a split. Its file panes and viewers receive the available dimensions. Terminal keys reach the active MyGo view while it has focus. Shell creation and cleanup run on workers. Windows embeds the pinned Ghostty runtime in the executable. [Desktop lifecycle](../../../src/app/desktop/terminal.go) · [Terminal layout](../../../src/app/desktop/terminal_view.go) · [Build and run](building.md)

## Acceptance

Show the terminal from Files. Drag both layouts and switch back to confirm that each keeps its size. Add a session and switch to a graphic document. Confirm the same terminal tab and output remain visible. Press Escape with terminal input focused and confirm the document stays open. Hide the panel and confirm the page fills the right workspace area again. Reopen it and confirm the previous session is active. [Native and PTY tests](../../../src/app/desktop/terminal_test.go)

[Class diagram](../class-diagrams/workspace-terminal.mmd) · [Artboards](../design/34-workspace-terminal.uipreview)
