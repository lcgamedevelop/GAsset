# Workspace Terminal

The main desktop window provides a local terminal from MyGo. Use the terminal button in the expanded sidebar footer to show or hide it. The terminal opens below the current page by default and shares the right workspace area. Drag the divider to resize the panes. Use the placement button in the terminal toolbar to switch between bottom and right. Each orientation remembers its split size in the current window. An open terminal follows the available workspace size when the sidebar is collapsed or expanded. [Workspace sidebar](workspace-sidebar-collapse.md)

## Shell Sessions

The panel starts hidden. Showing an empty panel opens a local system shell. Use **New Terminal Session** to add shells, with up to eight per window. The configured shell and startup directory apply when a session is created. Use the standalone command or existing grants for MCP automation. [Standalone MCP](mcp-host.md#desktop-and-command-line)

Select a tab title to focus its shell. The close button inside each tab ends that session. Closing an inactive tab keeps the active shell. Closing the active tab selects its next neighbor, or the previous neighbor at the right end. Closing the last tab shows the empty prompt and focuses the add action. The panel's directional **Hide Terminal** button restores the full workspace and keeps shells running. Opening Settings covers the workspace until you return, and quitting releases the sessions.

The wide layout keeps tabs in one strip when space allows for two standard tabs and the fixed panel actions. When the strip overflows, use a horizontal touchpad gesture, Shift with the mouse wheel, or drag the horizontal scrollbar. The scroll track sits below the tab hit targets. Add, placement, and hide stay outside the scrolling region. A newly active tab comes into view. Closing an inactive tab keeps the scroll offset within the remaining range.

In the compact layout, the active tab has its own close and a session list when several shells are open. Each row in the list has a title and its own close. Scroll the list when its height is constrained. Escape or an outside press dismisses it. Keyboard focus returns to a valid control after a session closes or its input is still starting. [Tab layout artboards](../design/workspace-terminal-tab-actions.uipreview)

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

The desktop window owns the dock and its sessions, scroll offsets, and focus. The same right pane renders Files, Version Control, remote browsing, and graphic documents before and after a split. The tab and list controls use distinct keys tied to the session ID. Both close actions cancel the same shell lifecycle. MyGo handles native scroll and focus. The startup worker publishes through `Window.Update` or disposes a shell canceled before publication. The dock disposes published shells on workers. Windows embeds the pinned Ghostty runtime in the executable. [Desktop lifecycle](../../../src/app/desktop/terminal.go) · [Terminal layout](../../../src/app/desktop/terminal_view.go) · [Build and run](building.md)

## Acceptance

Show the terminal on a local or remote workspace page and open shells. In a wide dock, open eight sessions and scroll to both ends. Verify fixed panel actions, keyboard access, and independent close with the scrollbar visible. Close an inactive tab, close the active tab, and close the last tab. Check selection, live output, focus, and the empty prompt. In a narrow dock, reach and close a lower list entry. Verify that Escape closes the list and reaches the shell when the list is closed.

Switch and resize both dock orientations. Hide and reopen the panel, and test close during startup or after a launch error. Compare the resulting UI with the artboards. For the Windows package, repeat shell startup, scrolling, session close, compact selection, and hide/reopen with isolated state. Run tool discovery through the packaged standalone command. [Native tab tests](../../../src/app/desktop/terminal_tabs_test.go) · [PTY and split tests](../../../src/app/desktop/terminal_test.go)

[Class diagram](../class-diagrams/workspace-terminal.mmd) · [Dock artboards](../design/34-workspace-terminal.uipreview) · [Tab layout artboards](../design/workspace-terminal-tab-actions.uipreview)
