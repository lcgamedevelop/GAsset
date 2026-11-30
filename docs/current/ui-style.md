# UI and Control Standard

Shell, Files, Settings, and built-in plugins share compact MyGo sizing, type, states, and action order. Use this for artboards and UI review. [Current layout](ui-bindings.md#layout-and-interaction)

## Dimensions and Type

Values are logical pixels at default type. Artboards use 1920 × 1080. Runtime measures text under window, OS scale, and font settings. Height is the greater of the design value and font needs. Files uses configured row and thumbnail sizes.

| Use | Standard |
| --- | --- |
| Dividers, borders, focus | 1 px ordinary, 2 px focus with 2 px gap. Single divider between adjoining regions, shared edges for stacked panels |
| Spacing | 4 px adjacent tools and small adjustments, 8 px icon/text and cell padding, 12 px form groups and menu padding, 16 px page/dialog inset, 24 px sections |
| Corners | 4 px controls, menu and selected rows. 6 px dialog/popover. Toggle radius equals half height. Continuous lists stay square |
| Type size / line height | 13/20 body, buttons, inputs, and lists. 12/18 help, metadata, status, and headers. 13/20 medium group and selected nav. 15/22 medium page/dialog title. Use monospace for aligned numbers, hashes, code, and diffs as needed |
| Icons | 16 px tools, navigation, menus. 12 px sorting, arrows, inline state. Use the catalog accent for application roles and size the click area by control height |
| Heights | 28 px toolbar/search/menu/status, 30 px form controls, 32 px navigation, 38 px file header, 26 px file rows. Settings rows at least 44 px for one line, 54 px with one help line |

Center button text on both axes. Align input, path, sidebar, and table text to content bounds and center vertically with icons. Right-align numeric columns.

Settings fields put the label and help together and reserve the restore slot immediately before the property control. Move the property group below the description in a narrow window. Separate fields and repeated records with a one-pixel divider. Use the same action columns within a list and place page actions in a shared right-aligned row.

Identify fixed and scrollable regions. Fix toolbar, header, dialog actions, or Settings heading when useful. Collapse low-frequency tools into menus as width shrinks. Keep path, primary action, cancel, and errors visible. File panes use empty-space context menus for collapsed tools. Align right-hand form controls, use dropdowns from 180 px, and wrap long labels. Prioritize current path segment and expose full filenames in tooltip or info. Check enlarged text, translations, and scaling.

## Color and State

| Roles | Use |
| --- | --- |
| `window`, `sidebar`, `surface`, `raised` | Background, nav, content/table, menus/dialogs |
| `text`, `text_muted`, `text_disabled` | Normal/selected, secondary, truly disabled |
| `divider`, `control_border` | Content divider and distinguishable control edge |
| `hover`, `selected`, `focus` | Hover, selection, keyboard focus. Selection and focus may coexist |
| `action`, `action_text`, `track` | Primary button/on track, its text/thumb, off track or remaining progress. Off thumb uses `text` |

Use semantic roles for app drawing and original colors for user media. Keep an application icon's theme accent through hover and selection, and dim disabled artwork with its control. Combine icons, shape, or text with color for status. Text needs 4.5:1 and control edges and focus 3:1 against adjacent colors. Fine dividers aid alignment. Keep selection visible, show local hover, and draw focus last. Show press within bounds. Disabled controls keep dimensions and lose actions.

## Control Choice

| Control | Guidance |
| --- | --- |
| Button | One filled primary per form/dialog. Secondary uses outline or text. Destructive names give verb and object. Footer Cancel left and action right with 8 px gap. Pad buttons 12 px horizontally |
| Icon button | Established short action such as Back, Refresh, Sort, or menu. Give readable name, tooltip, and selected state where applicable |
| Search and input | Label purpose, optionally give example. Search has clear. Field errors below it combine icon and text. Preserve caret, selection, and scroll while editing |
| Dropdown, checkbox, toggle | Dropdown for one enum, searchable when long. Checkbox for multiselect or submit-time choice. Toggle for immediate boolean, with fixed track and stable pending anchor |
| Slider and number | Pair continuous sliders with the current value. Add exact numeric input in the same column if needed. Keep units next to numbers and support keyboard steps |
| List, table, tree | Compact rows, shared file selection conventions, left text and right numbers, sort arrow in header, 16 px tree indent. Stable IDs preserve selection and focus across virtualization |
| Tabs and navigation | Tabs for peer content on one page and sidebar for modules or Settings. Active item has background and readable text state. Back restores position and selection |
| Menu and tooltip | Group actions and align icons, labels, and shortcuts. Check the selected option and group destructive actions separately. Explain shortcut or meaning in tooltip and keep errors and next steps at the origin |
| Dialog | Use for required confirmations or independent submissions. State action, object, and consequences. Focus safe action or first input, then return focus to opener |
| Progress and empty | Show count or fraction when known, spinner and phase otherwise. Short refresh stays at its source. Long work goes to task center. Empty state gives condition and direct action. Keep visible data and anchors during loading |

## Input, Feedback, and Recovery

- Tab and Shift+Tab follow visible order. Arrows navigate in menus, trees, and lists. Enter activates focus. Esc closes the innermost cancellable overlay. Trap focus in dialogs and preserve system text editing shortcuts.
- Keep controls and layout while waiting, show the current operation, prevent duplicate submissions, and allow cancellation where supported. Show actionable errors at their source, retaining input for retry. Reflect success in data and observable state.
- Reuse pending/error patterns for deadline, permission, network, and conflict. State affected object and next action. Remote refresh keeps prior data with a refresh indicator.
- Provide menu or keyboard equivalents for double-click, drag/drop, and icon-only actions. Mark target and action for files and folders and clear on exit.
- Use motion for menu, waiting, and state changes. Make theme and focus visible on the first frame. Follow reduced motion with instant changes and static phase text.
- Ship copy in locale resources. Align action names in controls, shortcuts, and MCP docs. Check long labels and truncation hints in both modes and at larger sizes.
- Use platform window controls, menus, and pickers with platform focus and shortcuts. Use MyGo scrolling, hit areas, and scrollbars in drawn regions. Keep header and rows aligned when a scrollbar appears.

## Maintenance

Start with shared MyGo controls, theme roles, and presets. Fill reusable gaps in the common layer and document purpose, dimensions, states, and ownership. Check Files, Settings, and consuming plugins when presets change, and update Light/Dark artboards, mind maps, and contracts.

Review default, hover, focus, selected, disabled, waiting, failure, cancellation, recovery, long text, empty data, narrow panes, and enlarged fonts. Document native differences in the owning contract and validate equivalent paths. [Artboard maintenance](ui-design.md)
