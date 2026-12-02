# Application Settings

Settings opens over the current workspace with six categories and eighteen pages. Select a category's full row to toggle its submenu and show all its pages together. Select a child to open that page alone. Both views use the same controls, drafts, and owning services. Back or Esc returns through the existing draft-confirmation flow. [Native composition](../../../src/app/desktop/settings_pages.go) · [Settings artboards](../design/02-settings.uipreview) · [Ownership diagram](../class-diagrams/settings-navigation.mmd)

## Settings Directory

| Category | Pages and contents |
| --- | --- |
| Application preferences | **General:** startup page, window close behavior, language, and software updates. **Appearance and colors:** theme, font size, number format, palettes, text and control preview. **Custom icons:** colored defaults and artwork replacements. **Keyboard shortcuts:** editable platform bindings and conflict checks. |
| Files and workspaces | **Browsing and display:** layout, double-click action, path completion, hover information, folders first, hidden files, row height, thumbnail size, table alignment. **File operations:** delete confirmation, name conflicts, internal drag behavior. **Workspaces and folders:** registrations and bound directories. **Ignore rules:** global, workspace, directory, and explicit path rules. |
| Documents and thumbnails | **Document history:** independent history counts for UI Preview, Class Diagrams, and Mind Maps. **Image thumbnails:** enabled formats, output size, source file and decoded pixel limits. |
| Tools and connections | **Remote connections:** saved server profiles and add/edit dialogs. **Server settings:** current resource server, transfer policy, and expandable advanced status. **Automation and MCP:** current local-workspace permissions, endpoint, configuration, and revocation. **Terminal:** session startup, appearance, input, and output history. |
| Performance and maintenance | **Cache and cleanup:** selected-workspace cache usage and application cleanup policy. **Resource tasks:** current background work and the existing Task Center entry. |
| Plugins | **Installed plugins:** installation, enable/disable, removal, and bundled-package restoration on the selected host. **Unity projects:** local detection defaults, ignore defaults, and current-workspace project actions. |

General controls the application language. Browsing and display controls file presentation. Document history groups the three document providers and gives each its own settings. Installed plugins lists packages and their lifecycle actions.

History, image-thumbnail, and Unity settings belong to this computer's plugins. They remain in the directory when a resource server is selected, with a local-only explanation in place of editable local values. Their parameters and resets are omitted from remote search and category restore. Missing plugins show an availability explanation. Local and remote package management retain separate state and authority. [Package boundaries](plugin-boundaries.md)

**Performance and maintenance → Cache and cleanup** shows generated and downloaded thumbnail storage with independent last-use retention. Defaults are 30 days for generated previews and 7 days for downloads. The retention sweep also runs when quota cleanup is off. [Thumbnail cache](plugins/thumbnail-plugin.md#cache-and-scheduling)

## Search and Navigation

**Search menus** filters category and page names. Matching branches open temporarily; clearing the query restores their normal expansion state. **Search settings** matches labels and descriptions in English and Simplified Chinese across the entire directory. Individual preference results use the same controls and current values; dedicated forms have a **Locate** action.

Locate opens the owning page, expands its category, highlights the entry, and scrolls it into view once. Fields keep their original order, and the user can scroll away. **Back to results** restores the content query. The two searches are independent, and content search disables the page-level defaults action to avoid an ambiguous scope. Changing a view still confirms unsaved palette edits. [Navigation artboards](../design/43-settings-navigation.uipreview)

## Editing and Saving

Application preferences save immediately through their existing owner. Document history accepts 1–1000 entries for each supported type, defaulting to 100. All three number editors share one page but retain independent drafts and Save buttons. Reducing a display count preserves older records. [Document history](document-history.md)

Image-thumbnail, Unity, ignore-rule, and server-policy editors retain explicit saves and provide **Discard changes** for their own drafts. Discarding a form does not reload other forms. Palette editing retains its own copy, save, remove, and discard-confirmation flow. Server status refreshes automatically while the page is open; it has no manual refresh control. [Transfer policy](mcp-host.md#transfer-settings) · [Themes](ui-theme.md)

Remote connections show saved records with aligned edit/remove slots. **Add connection…** and **Edit** open a dialog containing name, MCP address, and key. Cancel keeps the saved profile unchanged and clears the entered key. Existing connection validation, key storage, and server identity checks remain with the profile service.

## Aligned Settings Rows

Settings keeps the Back row and content header at the same height, with aligned dividers. Title, content search, and the single **Restore default settings** action share one row. Each form groups related entries under a heading and the shared one-pixel divider.

Property rows align descriptions and controls. At narrow widths the control area moves below the description. Information, status, and action columns retain their positions across repeated workspace, directory, plugin, connection, icon, palette, and project records. Unavailable actions keep their reserved slots. Text wraps or truncates within its own bounds; shortened values have full tooltips. Default icons and live navigation share the same theme accents. [Row layout](../class-diagrams/settings-row-columns.mmd) · [Icons](icons.md#application-role-colors)

Workspace registration actions are separate from directory actions. Removing a registration keeps its source files. Installing a plugin is above the package list. Packages and detected projects continue to use their existing generation and revision checks. [Workspaces](filesystem.md) · [Plugin field layout](../design/49-settings-plugin-layouts.uipreview)

## Restore Defaults

A modified property shows one restore icon immediately before its editor. The empty slot at its default keeps the editor aligned. Restoring one staged entry preserves drafts in other entries.

The header restore asks for confirmation and names the selected page or category. Categories restore their child pages. Language belongs to General's reset; moved file display values belong to Browsing and display; deletion, conflicts, and internal drops belong to File operations. Document history uses provider-specific keys for each entry and includes all supported local history types for a page reset. Installed plugins restores disabled bundled-package switches without reinstalling or removing packages.

Bulk restore preserves workspaces, bound directories, saved connections, plugin packages, custom palette records, retained document history, and workspace-local ignore data. Missing local providers and unauthorized remote operations are excluded. The header action stays disabled when no reset is available or while a relevant write is active. [Defaults diagram](../class-diagrams/settings-defaults.mmd)

## Live Settings Updates and MCP

Desktop and MCP callers use the same owning services. The window applies committed changes through its normal update path. Selected page, menu search, content query, and unrelated drafts stay in place. The server page reads the selected resource server automatically and preserves unrelated transfer-policy drafts.

The existing administration tools `gasset.framework.application.settings` and `gasset.framework.application.configure_settings` retain their parameters and results. Provider history, thumbnails, Unity, ignores, transfers, and lifecycle operations retain their existing tools. This consolidation changes the Settings projection and navigation, without changing persisted schemas or introducing a second settings store. [Shortcut parameters](keyboard-shortcuts.md#mcp-settings) · [Desktop store](../../../src/framework/preferences/desktop_store.go) · [MCP registration](../../../src/framework/automation/desktop_settings.go)

## Local Automation

Open **Tools and connections → Automation and MCP** with a local workspace selected. Choose permissions and enable local MCP. Permission drafts belong to individual workspaces. An enabled workspace shows its own endpoint, client configuration, and confirmed revocation action. Without a local workspace, the page prompts for one; a selected remote host shows an explanation instead of the retained local grant. [Automation implementation](../../../src/app/desktop/automation.go)

## Software Updates

Open **Application preferences → General → Software updates** for the running version. Signed Windows, macOS, and Linux builds check their fixed stable or development feed, show release notes, and can install the update before restarting. The update acts on the application running this Settings window. [Update states and MCP commands](desktop-updates.md)

## Acceptance

The native tester covers all eighteen pages in both locales, independent history drafts and external updates, category selection, menu/content search, late-field reveal, scoped defaults, management columns, and cancelable connection editing. Native render evidence is emitted only when `GASSET_SETTINGS_EVIDENCE_DIR` is set. Use isolated state for packaged checks. [Verification](testing.md)
