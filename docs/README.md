# GAsset Documentation

The project overview explains installation and the desktop and headless modes. [English overview](../README.md) · [Simplified Chinese overview](../README.zh-CN.md)

The two delivery skills share one requirement workflow and artifact layout. [Requirement delivery](current/documents/development.md#requirement-delivery) · [Directory layout and migration](current/documents/development.md#documentation-layout-and-migration)

## Current Implementation

| Area | Guides |
| --- | --- |
| Runtime and development | [Architecture](current/documents/architecture.md) · [Constraints](current/documents/architecture-constraints.md) · [Build and run](current/documents/building.md) · [Development](current/documents/development.md) · [Testing](current/documents/testing.md) |
| Contribution and release | [Contributing](../CONTRIBUTING.md) · [Versioning and releases](current/documents/releasing.md) · [Independent builds and split artifacts](current/documents/independent-component-builds.md) · [Stable and development packages](current/documents/building.md#build-targets) · [Desktop updates](current/documents/desktop-updates.md) · [Changelog](../CHANGELOG.md) · [Security reporting](../SECURITY.md) · [Third-party notices](../THIRD_PARTY_NOTICES.md) |
| Files, automation, and settings | [Directories and files](current/documents/filesystem.md) · [Incremental Files Tree](current/documents/incremental-files-tree.md) · [Files table alignment](current/documents/file-table-alignment.md) · [Extension filters](current/documents/file-extension-filters.md) · [Live Task Center](current/documents/task-center.md) · [Shared services and MCP](current/documents/systems.md) · [MCP host and Version Control](current/documents/mcp-host.md) · [Application settings](current/documents/settings.md) · [Resource types](current/documents/resource-types.md) |
| UI | [MyGo UI and commands](current/documents/ui-bindings.md) · [Keyboard shortcuts](current/documents/keyboard-shortcuts.md) · [Control standard](current/documents/ui-style.md) · [UI artboards](current/documents/ui-design.md) · [Artboard sources](current/design/) · [Workspace sidebar](current/documents/workspace-sidebar-collapse.md) · [Files and Version Control workspace layout](current/documents/workspace-ui-style.md) · [Workspace terminal](current/documents/workspace-terminal.md) · [Themes and palettes](current/documents/ui-theme.md) · [Icons](current/documents/icons.md) · [Window close](current/documents/window-close.md) · [Window theme](current/documents/window-theme.md) |
| Providers | [Packages and SDK](current/documents/plugin-boundaries.md) · [Plugin registration delivery](current/documents/plugin-registration.md) · [Document history](current/documents/document-history.md) · [Diagrams](current/documents/plugins/diagram-plugins.md) · [UI Preview](current/documents/plugins/ui-preview.md) · [Version Control](current/documents/plugins/version-control.md) · [Git operations](current/documents/plugins/git.md) · [Thumbnails](current/documents/plugins/thumbnail-plugin.md) · [Unity](current/documents/plugins/unity-types.md) · [DCC](current/documents/plugins/dcc-types.md) |

## Feature Mind Map

- [GAsset feature map](current/mindmaps/overview.mmd)
- [Resource thumbnail feature map](current/mindmaps/on-demand-resource-thumbnails.mmd)
- [Plugin registration and startup recovery feature map](current/mindmaps/plugin-registration.mmd)
- [Independent build and delivery feature map](current/mindmaps/independent-component-builds.mmd)

## Class Diagrams

- [Desktop and headless runtime](current/class-diagrams/go-runtime.mmd)
- [File panes](current/class-diagrams/file-panes.mmd)
- [Incremental Files Tree](current/class-diagrams/incremental-files-tree.mmd)
- [Files table alignment](current/class-diagrams/file-table-alignment.mmd)
- [File extension filters](current/class-diagrams/file-extension-filters.mmd)
- [Live Task Center](current/class-diagrams/task-center.mmd)
- [Thumbnail host](current/class-diagrams/on-demand-thumbnail-host.mmd) · [Local and remote delivery](current/class-diagrams/on-demand-thumbnail-delivery.mmd) · [Thumbnail artboards](current/design/55-on-demand-resource-thumbnails.uipreview)
- [Git resource comparison](current/class-diagrams/git-resource-comparison.mmd) and [workflow](current/documents/git-resource-comparison.md)
- [Viewer export menu and diagram SVG export](current/class-diagrams/diagram-svg-export.mmd)
- [Document history and viewer returns](current/class-diagrams/document-history.mmd)
- [Workspace terminal](current/class-diagrams/workspace-terminal.mmd)
- [Workspace sidebar layout](current/class-diagrams/workspace-sidebar-collapse.mmd)
- [Application and plugin icon colors](current/class-diagrams/compact-sidebar-icon-colors.mmd)
- [Files and Git workspace layout](current/class-diagrams/workspace-ui-style.mmd)
- [Settings navigation and search](current/class-diagrams/settings-navigation.mmd) · [Settings directory](current/documents/settings.md#settings-directory)
- [Settings field and record layouts](current/class-diagrams/settings-row-columns.mmd) · [Plugin settings artboard](current/design/49-settings-plugin-layouts.uipreview)
- [Settings headers, scoped defaults, and live updates](current/class-diagrams/settings-defaults.mmd)
- [Desktop update status and installation](current/class-diagrams/desktop-updates.mmd)
- [Component builds and release assembly](current/class-diagrams/independent-component-builds.mmd) · [Installed runtime and plugins](current/class-diagrams/installed-runtime-and-plugins.mmd) · [Startup artboards](current/design/independent-component-builds.uipreview)
- [Dev and main release workflow](current/class-diagrams/dev-main-release-flow.mmd)
- [Desktop shortcut editing and dispatch](current/class-diagrams/desktop-shortcuts.mmd)
- [Provider packages and workers](current/class-diagrams/plugin-boundaries.mmd)
- [Plugin registration runtime](current/class-diagrams/plugin-registration-runtime.mmd) · [Scoped dispatch](current/class-diagrams/plugin-registration-dispatch.mmd) · [Plugin artboards](current/design/plugin-registration.uipreview)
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

[Documents](plans/documents/) · [Mind maps](plans/mindmaps/) · [Class diagrams](plans/class-diagrams/) · [UI artboards](plans/design/)

- [Dev and main release workflow live acceptance](plans/documents/dev-main-release-rollout.md)
- [List and tree views for Git File changes](plans/documents/git-worktree-file-views.md) · [#101](https://github.com/lcgamedevelop/GAsset/issues/101)
