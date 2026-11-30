# Desktop Keyboard Shortcuts

Open **Settings → Application preferences → Keyboard shortcuts** to view and edit the bindings for the running platform. Search settings by action name and choose **Locate** to find it in its group. [Shortcut artboards](design/45-keyboard-shortcuts.uipreview) · [Ownership diagram](class-diagrams/desktop-shortcuts.mmd)

## Edit a Binding

Choose the binding button on the right of an action. For an action with several bindings, choose the binding or direction to edit. Press the new combination and choose **Save**. **Clear binding** removes the selected combination. An unassigned action can still be used from its ordinary controls. Escape and **Cancel** discard the draft and return focus to the binding button.

The editor names the other action when a chord is already in use in the same focus scope. Save becomes available after the conflict is resolved. For example, Files Search and Find in Preview can both use the same chord because their views take the shortcut in separate contexts. Standard control navigation and dismissal follow the platform, including Tab and Escape in the capture dialog. Path completion and focused search protect their text editing keys. Terminal-capable actions preserve the shell's input and clipboard keys.

The restore icon appears immediately before an edited binding. Choose it to restore that action's platform defaults. Use **Restore default settings** at the top of the page to restore all shortcut overrides. Binding changes take effect after saving and persist across workspaces and restarts. The file menus, tooltips, and open viewer update from the effective bindings. The tables below show the platform defaults.

## Files

Focus a local Files result with Tab or F6. Up and Down move the selection. In Icons, Left and Right move across tiles. In Tree, Left and Right close and open folders. Home and End move to the first and last result. Page Up and Page Down move through the visible results. Hold Shift with a selection movement to extend the range.

| Action | macOS | Windows |
| --- | --- | --- |
| Move the cursor and keep the selection | Option+Up or Down | Ctrl+Up or Down |
| Add or remove the focused item | Command+Shift+Space | Ctrl+Space |
| Select all displayed results | Command+A | Ctrl+A |
| Open the selected item | Command+O or Command+Down | Enter |
| Quick Look | Space | Space |
| Rename | Return | F2 |
| Copy, cut, paste | Command+C, X, V | Ctrl+C, X, V |
| Delete | Command+Backspace | Delete |
| Create a folder | Command+Shift+N | Ctrl+Shift+N |
| Copy path | Command+Option+C | Ctrl+Shift+C |
| Undo file operation | Command+Z | Ctrl+Z |
| Open the context menu | Shift+F10 | Shift+F10 or Menu |

Keyboard and menu actions share the current pane and file action checks. Select one item for a file action such as Rename or Delete. Paste and New folder use the current directory. Delete follows the existing trash confirmation preference. Text fields keep their usual editing and clipboard keys.

| Browse or search | macOS | Windows |
| --- | --- | --- |
| Focus search | Command+F | Ctrl+F |
| Edit path | Command+L | Ctrl+L |
| Open extension filters | Command+Shift+F | Ctrl+Shift+F |
| Go back or forward | Command+[ or ] | Alt+Left or Right |
| Go to the parent folder | Command+Up | Alt+Up |
| Refresh | Command+R | F5 |
| Clear or exit search | Esc | Esc |

Esc closes an open search popover and returns focus to its button. In inline search, Esc clears the query first and returns to the results when the field is empty. While editing a path, Tab fills the first suggested path when completion is enabled. Enter navigates and Esc cancels the draft.

## Workspace and Controls

Use Command+, on macOS or Ctrl+, on Windows to open Settings. F6 and Shift+F6 cycle through available workspace regions, including the sidebar, file panes, and the open terminal. Ctrl+` shows or hides Terminal. Command+Shift+J or Ctrl+Shift+J opens Task Center. Terminal reserves the region and terminal shortcuts and keeps its other shell keys.

Tab and Shift+Tab move between controls. In Settings, use Down from menu search to enter the navigation. Use Up and Down between rows, Left and Right to collapse and expand categories, and Enter or Space to activate the focused row. In the extension filter, Down from search enters the list. Use Left and Right for groups, then Enter or Space to toggle a group or suffix. Esc closes the active menu, popover, or dialog first and returns focus to its opener.

## Previews

Use Left or Right in Quick Look or a viewer to move to an available item in the originating order. Esc returns to the original list or diagram chooser. Within document find, Esc closes find first.

| View command | macOS | Windows |
| --- | --- | --- |
| Zoom in or out | Command+= or − | Ctrl+= or − |
| Fit | Command+0 or F | Ctrl+0 or F |
| Actual size | 1 | 1 |
| Find rendered text | Command+F | Ctrl+F |

The bundled WebView receives the desktop viewer chords with the current document revision. Native controls and the canvas use the same navigation and zoom handlers. Desktop shortcuts use existing workspace operations and MCP permissions.

## MCP Settings

The application administration tool `gasset.framework.application.settings` returns `shortcuts.platform` and `shortcuts.actions`. Each action reports its stable `id`, group, editability, effective chords, and platform defaults. Action arrays are ordered. An empty element represents an unused slot. The directional slots follow the order shown in the defaults.

Send a partial `shortcuts` object to `gasset.framework.application.configure_settings`. Each supplied action replaces its binding slots. Omitted actions retain their saved values. Shorter arrays clear the remaining slots. An empty array clears the entire action. The `reset` list restores individual actions. `resetAll` restores every action before applying any supplied replacements.

```json
{"shortcuts":{"bindings":{"rename":["Shift+F8"]}}}
```

Use case-sensitive key codes such as `KeyF`, `Digit0`, `F8`, `ArrowUp`, or `Escape`. The modifier names are `Primary` (Command on macOS and Ctrl on Windows), `Control`, `Alt`, and `Shift`. A chord contains one key and optional modifiers joined with `+`. Available slots and control keys are shown by the read operation. Validation rejects unknown actions, unsupported combinations, and conflicts before saving any part of the request. [Application settings](settings.md#live-settings-updates) · [Shortcut catalog](../../src/framework/shortcuts/catalog.go)
