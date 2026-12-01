# GAsset Documentation

The project overview explains installation and the desktop and headless modes. [English overview](../README.md) · [Simplified Chinese overview](../README.zh-CN.md)

## Current Implementation

| Area | Guides |
| --- | --- |
| Runtime and development | [Architecture](current/architecture.md) · [Constraints](current/architecture-constraints.md) · [Build and run](current/building.md) · [Development](current/development.md) · [Testing](current/testing.md) |
| Contribution and release | [Contributing](../CONTRIBUTING.md) · [Versioning and releases](current/releasing.md) · [Stable and development packages](current/building.md#build-targets) · [Signed desktop updates](current/desktop-updates.md) · [Changelog](../CHANGELOG.md) · [Security reporting](../SECURITY.md) · [Third-party notices](../THIRD_PARTY_NOTICES.md) |
| Files, automation, and settings | [Directories and files](current/filesystem.md) · [Incremental Files Tree](current/incremental-files-tree.md) · [Files table alignment](current/file-table-alignment.md) · [Extension filters](current/file-extension-filters.md) · [Live Task Center](current/task-center.md) · [Shared services and MCP](current/systems.md) · [MCP host and Version Control](current/mcp-host.md) · [Application settings](current/settings.md) · [Resource types](current/resource-types.md) |
| UI | [MyGo UI and commands](current/ui-bindings.md) · [Keyboard shortcuts](current/keyboard-shortcuts.md) · [Control standard](current/ui-style.md) · [UI artboards](current/ui-design.md) · [Workspace sidebar](current/workspace-sidebar-collapse.md) · [Files and Version Control workspace layout](current/workspace-ui-style.md) · [Workspace terminal](current/workspace-terminal.md) · [Themes and palettes](current/ui-theme.md) · [Icons](current/icons.md) · [Window close](current/window-close.md) · [Window theme](current/window-theme.md) |
| Providers | [Packages and SDK](current/plugin-boundaries.md) · [Document history](current/document-history.md) · [Diagrams](current/plugins/diagram-plugins.md) · [UI Preview](current/plugins/ui-preview.md) · [Version Control](current/plugins/version-control.md) · [Git operations](current/plugins/git.md) · [Thumbnails](current/plugins/thumbnail-plugin.md) · [Unity](current/plugins/unity-types.md) · [DCC](current/plugins/dcc-types.md) |

## Feature Mind Map

- [GAsset feature map](current/mindmaps/overview.mmd)

## Class Diagrams

- [Desktop and headless runtime](current/class-diagrams/go-runtime.mmd)
- [File panes](current/class-diagrams/file-panes.mmd)
- [Incremental Files Tree](current/class-diagrams/incremental-files-tree.mmd)
- [Files table alignment](current/class-diagrams/file-table-alignment.mmd)
- [File extension filters](current/class-diagrams/file-extension-filters.mmd)
- [Live Task Center](current/class-diagrams/task-center.mmd)
- [Git resource comparison](current/class-diagrams/git-resource-comparison.mmd) and [workflow](current/git-resource-comparison.md)
- [Viewer export menu and diagram SVG export](current/class-diagrams/diagram-svg-export.mmd)
- [Document history and viewer returns](current/class-diagrams/document-history.mmd)
- [Workspace terminal](current/class-diagrams/workspace-terminal.mmd)
- [Workspace sidebar layout](current/class-diagrams/workspace-sidebar-collapse.mmd)
- [Application and plugin icon colors](current/class-diagrams/compact-sidebar-icon-colors.mmd)
- [Files and Git workspace layout](current/class-diagrams/workspace-ui-style.mmd)
- [Settings navigation and search](current/class-diagrams/settings-navigation.mmd) · [Six categories and eighteen pages](current/settings.md#settings-directory)
- [Settings field and record layouts](current/class-diagrams/settings-row-columns.mmd) · [Plugin settings artboard](current/design/49-settings-plugin-layouts.uipreview)
- [Settings headers, scoped defaults, and live updates](current/class-diagrams/settings-defaults.mmd)
- [Signed desktop updates](current/class-diagrams/desktop-updates.mmd)
- [Dev and main release workflow](current/class-diagrams/dev-main-release-flow.mmd)
- [Desktop shortcut editing and dispatch](current/class-diagrams/desktop-shortcuts.mmd)
- [Provider packages and workers](current/class-diagrams/plugin-boundaries.mmd)
- [Remote MCP](current/class-diagrams/remote-mcp.mmd)
- [MCP host and Git runtime](current/class-diagrams/mcp-host-git.mmd)
- [Version Control with Git and SVN](current/class-diagrams/version-control.mmd) · [Artboards](current/design/54-version-control.uipreview)
- [Git branch history](current/class-diagrams/git-history-branches.mmd) · [Commit history artboards](current/design/51-git-history-branches.uipreview)
- [Git changed files list and tree](current/class-diagrams/git-commit-file-views.mmd) · [Changed files artboards](current/design/52-git-commit-file-views.uipreview)
- [Git staging and inline commit](current/class-diagrams/git-inline-commit.mmd) · [File changes and commit artboards](current/design/53-git-inline-commit.uipreview)
- [Direct Git operations](current/class-diagrams/git-direct-operations.mmd) · [Operation artboards](current/design/53-git-inline-commit.uipreview)
- [MCP Files views and reviewed paste](current/class-diagrams/mcp-files-view.mmd)

## Plans

Proposals enter this index during review. [Planning workflow](../.agents/skills/gasset-plan/SKILL.md)

- [Dev and main release workflow rollout](plans/dev-main-release-rollout.md)
