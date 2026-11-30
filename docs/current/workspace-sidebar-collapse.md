# Workspace Sidebar

Use the toggle in the Plugins header to switch between **Normal** and **Collapsed**. Both states use the same navigation rows and vertical layout. The active page fills the remaining workspace. Workspace switches keep the divider at the same position. [Resize issue #53](https://github.com/lcgamedevelop/GAsset/issues/53) · [Animation issue #55](https://github.com/lcgamedevelop/GAsset/issues/55) · [Workspace switching issue #66](https://github.com/lcgamedevelop/GAsset/issues/66)

## Interaction

- In Normal, drag either side of the vertical boundary or use Left and Right on its focused divider. The sidebar has a minimum width of 96 logical px. The upper limit reserves the workspace's minimum width and the divider grip. The sidebar and workspace edges follow the drag together.
- In Collapsed, the sidebar uses a 36 logical px rail. Plugin glyphs, colored workspace initials, and the Settings icon keep their leading positions. Each control retains its full accessible name and tooltip. The toggle and Add Workspace buttons stay at the trailing edge of their respective headers.
- Drag the horizontal divider between Plugins and Workspaces in either state, or use Up and Down while it has focus. Both states use the same section share. Each section scrolls independently and retains its offset when toggled or after returning from Settings. Selecting another workspace can reveal that row.
- Use **Add Workspace** or drop a folder on the workspace section. Workspace selection fills the row. The trailing actions button appears on hover or keyboard focus where it fits. Right-click, Shift+F10, or the Menu key opens the same row actions in either state.
- The footer is one 30 logical px row. Normal places Settings, the terminal icon, and the active host from the left inset in that order. The host button shows only a monitor for Local or a cloud for a resource server. At minimum width all three fit as icons. Collapsed shows Settings alone in the same position. Returning from Settings restores focus to its button.

[Sidebar artboard](design/36-workspace-sidebar-collapse.uipreview) · [Plugin icon colors](icons.md) · [Workspace terminal](workspace-terminal.md)

## Motion

The toggle animates the trailing boundary over 180 ms with ease-out. The leading glyphs and row heights stay fixed. Single-line captions start at a fixed position and clip against the available width. The footer keeps the Normal control positions through the motion and retires trailing controls as their hit areas stop fitting. Toggling again reverses from the current width. Resizing the window applies its current bounds to the animation. A workspace switch keeps the width target. The desktop's Reduce Motion preference applies the target immediately.

## Desktop Ownership

`Desktop.view` calls `workspaceShell`. The sidebar, toggle, and workspace are stable keyed siblings. MyGo samples one width for the divider, navigation, and offset passed to `workspaceRegion`. The native width splitter is active in settled Normal. The workspace keeps 3 px of clearance beyond the line in both states. Manual width changes follow pointer and keyboard input directly.

The native section splitter updates the window's `sidebarShare`. The section bounds reserve the header and one row using the current font metrics and footer height. Both scrollers track their offsets in window state. The selected page, file pane, document viewer, and terminal sessions retain their existing owners.

Each desktop window owns a preferred Normal width in logical pixels and saves it with the window geometry under its MyGo state key. The layout writer saves manual changes. A window's first launch with a legacy profile imports the startup workspace's earlier width and stores it with the window state. Later workspace selection and presentation restore leave the preferred width in place. Animation and temporary window limits use the current frame's width. Expanding or increasing the available space restores the preferred width within the current bounds. Each new window starts in Normal.

[Class diagram](class-diagrams/workspace-sidebar-collapse.mmd) · [Sidebar implementation](../../src/app/desktop/sidebar.go) · [Workspace layout](workspace-ui-style.md)

## Acceptance

1. Drag from both sides of the width divider and with its arrow keys. Check that the workspace edge follows the sidebar. Confirm that the expanded width returns after temporarily narrowing the window.
2. Drag the section divider in Normal and in Collapsed. Toggle after each adjustment and compare section heights and scroll offsets. Open Settings and return to the sidebar. Verify that the same positions and Settings focus are restored.
3. Sample an intermediate animation frame. Compare leading icon pixels and visible caption prefixes. Check the workspace WebView at its edge, reverse the toggle, and drag the section divider while the width changes. Enable Reduce Motion and confirm the width changes immediately.
4. Use an 800 by 560 logical px window and the 22 px font preset. Open workspace actions by mouse and keyboard. Check the left-aligned Normal footer and the single Collapsed Settings control. Verify that Files selection, the document viewer, and both terminal placements retain their state when toggled.
5. Open the host menu from Local, switch to a resource server, and choose a local workspace from the **Local** entry. Compare the monitor and cloud icons in the footer and menu. Verify that short and long server names keep the same button bounds and appear in full in the tooltip.
6. Drag the sidebar divider, switch between two workspaces, and compare the divider and Files toolbar positions as both pages load. Drag to a different width and repeat. Collapse, switch workspaces, and expand to the chosen width. Relaunch and verify the window restores that width.

[Native control tests](../../src/app/desktop/sidebar_test.go) · [Terminal tests](../../src/app/desktop/terminal_test.go)
