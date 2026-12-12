# Files Table Alignment

Open **Settings → Files and workspaces → Browsing and display → File table alignment**. The choice applies to Details and Tree in every local Files pane and is saved per desktop profile. [Settings directory](settings.md#settings-directory)

| Choice | Headings and values |
| --- | --- |
| Start | Align to the leading edge of the column content area. This is the default. |
| Center | Center the content within its column content area. |
| End | Align to the trailing edge of the column content area. |

Use Settings search to locate the field in English or Simplified Chinese. Reset Browsing and display to restore Start. If a save fails, the current alignment stays applied and Settings reports the save failure. [Application settings](settings.md)

## Table layout

Each column uses its chosen alignment for the heading and sort mark as a group and for the cell content. Size values, pending-size spinners, and the Created placeholder follow the same choice. In Name cells the icon and filename move together. The filename can shrink within its lane. With **File information on hover** off, Name cells reserve the trailing **Open Details** slot so that displaying the button leaves the filename in place.

Tree disclosure stays at the leading edge of each row. Name has a 120 logical px minimum. A narrow Name column caps the displayed indentation to fit the disclosure, icon, a 12 logical px caption reserve, and the details button when enabled. The cap uses the current column width and table padding. The native outline still uses the full depth for keyboard navigation. Sorting, column controls, row selection, and scroll position use the existing pane state.

[Settings and table artboard](../design/42-file-table-alignment.uipreview) · [Class diagram](../class-diagrams/file-table-alignment.mmd)

## Implementation

`preferences.Desktop.FileTableAlignment` stores `start`, `center`, or `end` as `fileTableAlignment` in the desktop settings record. `DefaultDesktop` supplies Start. Browsing and display submits the field change through the shared desktop settings store. The window applies the committed value when the store publishes it. [Desktop preferences](../../../src/framework/preferences/desktop.go) · [Desktop settings store](../../../src/framework/preferences/desktop_store.go) · [Browsing settings](../../../src/app/desktop/settings.go)

Details and Tree share `localizedFileColumns` and `fileTableCell`. MyGo uses `TableColumn.Align` for the native heading. The cell renderer uses that value for the row content. Tree reads the Name width from the native column state in the outline Prefix callback, after header resize handling. This is a desktop presentation setting. The Files and MCP view handlers retain their existing data and commands. [File columns](../../../src/app/desktop/file_columns.go) · [File cells](../../../src/app/desktop/files.go) · [Tree](../../../src/app/desktop/outline.go)

## Verification

- Check Start, Center, and End with Details and Tree, including sorting, column resizing and reordering, and retained pane state. The native tests measure heading and value placement, including the pending-size spinner and Created placeholder.
- Narrow Name to 120 logical px with the largest font and File information on hover off. Expand a deep branch using its arrow and the keyboard, then open the inspector from its selected row.
- Search for the setting, verify both locales, and reopen the application to check the saved value. Restore the default for the field or page and check Start. Force a write failure and check that Settings reports the error while the last saved alignment remains applied.

[Native table tests](../../../src/app/desktop/file_table_alignment_test.go) · [Settings tests](../../../src/app/desktop/settings_test.go) · [Preferences tests](../../../src/framework/preferences/desktop_test.go) · [Testing](testing.md)
