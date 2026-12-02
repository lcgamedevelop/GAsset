# File Extension Filters by Plugin

In Files, open **Filter** in the pane toolbar and check a group or individual extensions. Search or scroll the options. The selected chips appear below the toolbar with **Clear all** at the end. [Feature map](../mindmaps/overview.mmd) · [Artboards](../design/39-file-extension-filters.uipreview) · [Class diagram](../class-diagrams/file-extension-filters.mmd)

## Desktop Interaction

The list shows categories at the first level and exact suffixes directly below them. Each enabled plugin contributes a category. Its registered spellings and observed case variants appear once per spelling in that category. Categories use localized labels where available and sort by stable provider ID. **Unregistered** lists other observed extensions, with **No extension** first. Selecting extensions shows matching files and keeps folders available for navigation.

Suffixes are indented one level. Each category starts with a checkbox followed by the same disclosure arrow used in the file tree and then the category name.

Click a category name or its arrow to expand or collapse its suffixes. Each time the menu opens, **Unregistered** starts collapsed and the registered categories start expanded. Collapsing a category keeps its selected suffixes applied. Search opens categories with matches, and clearing the search restores the expansion state from browsing.

Every category has a checkbox in both local and remote Files. Click it to select all eligible extensions shown under that heading. Unchecking an extension leaves the group checkbox in a mixed state. Click the mixed checkbox to restore the missing selections, or click a checked group to clear its extensions. Search limits the group action to the matching extensions. A group that would exceed the current selection limit is disabled until you narrow the search or remove some selections.

Search and matching are case-sensitive. For example, `.png` and `.PNG` are independent selections. If the same spelling appears in multiple registrations, its checkboxes share one selection. A declared compound suffix such as `.tar.gz` matches that entire ending. The observed final suffix `.gz` includes files ending in `.tar.gz`. **No extension** matches a basename with no dot. A leading or trailing dot counts as a suffix. The selection applies in Details, Icons, and expanded Tree folders, including matching hidden, ignored, and link rows when those rows are displayed. New suffix choices come from the workspace index and enabled manifests.

Click a chip's × or activate it with the keyboard to remove just that choice. Scroll the chip row horizontally when it overflows. **Clear all** stays beside the row and preserves the text in the option search. Escape closes the popup and returns focus to Filter. Choices are independent for each Files pane and remain selected during provider and index refreshes.

## Local Preparation

Opening a local workspace starts preparing its extension options from the available index and enabled providers. Index completion and subsequent catalog or provider revisions refresh that workspace's options in the background. Each workspace session shares one prepared snapshot across its Files panes. The Filter popup reads it as soon as it is ready. Opening or closing Filter has no effect on the task.

**Task Center** shows the workspace, phase, and progress. Use **Cancel task** while an attempt is running. After cancellation or failure, use **Retry loading extensions** in Filter. Filter shows discovery, indexed coverage, or errors as applicable. A catalog refresh can display the previous options while work runs. Changing providers withdraws groups from the earlier registration revision. Closing the workspace cancels its work and retires its task.

Repeated changes share one active attempt and coalesce into a follow-up. Search usually filters the prepared options in the pane. If the discovery limit was reached, entering a narrower query can run a search in the same task slot so that options outside the initial result remain discoverable. The search result belongs to the pane's current query, workspace session, and revisions. [Live Task Center](task-center.md)

## Workspace MCP

| Tool | Input and scope |
| --- | --- |
| `list_file_extensions` | Local workspace grant. Optional case-sensitive extension substring `search`. Reads the workspace's visible index and enabled registrations. |
| `gasset.framework.resource.file_extensions` | Host workspace grant. Pass the granted `root_id` and its mount-relative `path`, with an empty path for its root. Optional `search` uses the same matching rule. Reads enabled registrations and indexed files visible to remote browsing in that directory. |
| `browse_files`, `list_assets` | Optional `extensions` array. A file can match any selected exact suffix. Supply `types` to also constrain the result by type ID. `browse_files` keeps folders visible. |
| `gasset.framework.resource.browse` | Optional `extensions` array. Matches exact suffixes in the granted remote directory and keeps folders visible. |

Discovery returns `groups` with `plugin_id`, `label`, and `types`. Each type has `type_id`, `label`, and `extensions`. `unregistered` contains other exact spellings. `types_revision` and `catalog_revision` identify the snapshots. `complete` reports index coverage. `limited` indicates the option budget was reached. Narrow `search` for a smaller result. Retry if the catalog or provider revision changes during discovery. These tools return one option list per query.

Select up to 64 extensions with up to 32 UTF-8 bytes each, including the leading dot. Use `""` as an array element to select files with no extension. Omit the array or pass `[]` to clear the extension filter. Directory result paging follows each browse tool's contract. [Catalog queries](../../../src/framework/library/file_extensions.go) · [Provider grouping](../../../src/framework/plugins/file_extensions.go) · [Remote tools](../../../src/framework/automation/remote_host.go)

## Acceptance

Use a fixture with registered aliases, case variants, an unregistered extension, and a file without a suffix. Open the workspace and check that its preparation completes in Task Center before opening Filter. Open and reopen the popup and check that it reuses the options. Change the catalog or disable a provider and verify the automatic refresh. Cancel and retry an active pass and check its state. Use panes in different workspaces to check that options and typed searches follow each pane's session.

Check that each category lists distinct suffixes at a single child level. Expand **Unregistered**, select an extension, and collapse it. Check that the selection still filters results and reopening starts with the category collapsed. Select a category, clear one member, and check that its mixed checkbox can restore the missing selection. Verify that search reveals matching suffixes. Check the selection limit and scoped MCP discovery and browse results. Use a narrow pane and two split panes to check scrolling, keyboard activation, single removal, **Clear all**, and pane isolation. [Desktop tests](../../../src/app/desktop/file_filters_test.go) · [Headless test](../../../src/app/headless/file_extensions_test.go)
