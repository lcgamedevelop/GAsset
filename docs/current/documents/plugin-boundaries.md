# Plugin Packages and Ownership

MyGo supplies the platform, controls, input, and process primitives. The GAsset core owns the state directory, workspaces, mounted paths, catalog, file operations, task scheduling, and MCP. Plugins register format and feature contributions with the core. Desktop and headless load the same installed packages and resolve work through the same workspace and activation generations. [Runtime](architecture.md) · [Registration diagram](../class-diagrams/plugin-registration-runtime.mmd)

## Package and SDK

A plugin ZIP contains a root `manifest.json`, its target executable, and any declared assets. The [Go SDK](../../../src/sdk/protocol.go) uses protocol 2. The manifest declares the package ID, version, `GOOS/GOARCH` executable paths, worker actions, and optional contributions. The host validates the archive limits, IDs, paths, assets, and supported declarations before staging. It probes the worker identity and declared actions over bounded MCP stdio before activation. Both origins use the same installation layout under `providers/<package ID>/<installation ID>/`. [Package validation](../../../src/framework/plugins/manifest.go) · [Worker preparation](../../../src/framework/plugins/package_lifecycle.go)

A manifest can declare resource types, preview or comparison capabilities, views, settings pages, localized labels, and scoped worker commands and subscriptions. Collection views query a declared type through the shared catalog. Sidebar entries use the manifest index, with a stable ID as the tie-breaker. Built-in packages can bind to existing core operations such as Files browsing and version control. Version Control retains the `git` package ID and exposes Git and SVN through the same registered repository view. [Registry](../../../src/framework/plugins/registry.go) · [Version Control](plugins/version-control.md)

The package owns its icons, translations, and private dependencies. Locale files map keys to labels and may localize the package name and registered settings content. The Production Media settings page lists its declared thumbnail types. Its target bundle includes FFmpeg and its notices. [Packaging](building.md) · [Thumbnails](plugins/thumbnail-plugin.md)

## Resource Type Icons

Set the optional `icon` field on an entry in `types` to a package-relative SVG, PNG, or JPEG file. For example, the type `material` can declare `"icon": "icons/material.svg"` and include that regular file in its ZIP. The SDK and `provider_details` use the same manifest field. Type IDs with artwork must be unambiguous within a package. Multiple types may reference the same file.

The host validates declared icon paths and artwork before activation. Artwork may be up to 4 MiB. Bitmap edges may be up to 2048 px. SVG icons use the custom icon element and reference limits. Install and update publish decoded artwork with the package. Restart reloads installed artwork from its provider directory. Disable and remove withdraw the contribution. Files uses its default artwork when no active provider supplies type artwork. [Artwork validation](../../../src/framework/media/icon_artwork.go) · [Resource registry](../../../src/framework/plugins/resource_icons.go) · [Files icons](icons.md#resource-type-icons)

## Lifecycle

Open **Settings → Plugins → Installed plugins** for the selected host. The host assigns the origin. The official roster lists the nine default package IDs and their trusted bindings. The host reads each optional target ZIP from the application's `plugins/` directory and reserves the IDs when archives are absent. Use **Disable** or **Enable** to change activation. Enabled built-ins refresh at startup. A disabled plugin attempts a refresh on Enable. The external group supports installation, replacement, enablement, disablement, and explicit uninstall.

The local ZIP picker opens a review with the target device, package, version, and worker permissions. It shows the installed version on replacement. The host verifies the reviewed archive and current activation generation before publishing. A candidate that fails validation leaves the previous installation available. Replacement retains the saved enablement. Older external packages with a mismatched SDK remain installed and inactive until an administrator installs a matching ZIP. The host keeps any legacy external package under a reserved ID inactive and allows removal of that generation.

The host commits the registry before publishing active contributions. Disable keeps the installation directory and withdraws its contributions. Uninstall withdraws the external registration and journals the exact directory for cleanup after work drains. Busy directories report `cleanup_pending`. Retry cleanup by installation ID. Workspace data and receipts stay with their workspaces. [Registry and worker calls](../../../src/framework/plugins/host.go) · [Installation and cleanup](../../../src/framework/plugins/package_lifecycle.go)

Files is a built-in package. When its active view retires, the desktop returns to the same workspace's mounted-folder overview. It can open workspace settings or plugin management from there. Enabling Files restores its sidebar entry. Select it to reopen the saved view when its location is still available. Core MCP logical views can continue to browse permitted mounted directories while Files is disabled. [Installed plugins and workspace artboards](../design/plugin-registration.uipreview) · [MCP logical views](mcp-host.md#logical-files-views-and-reviewed-paste)

## Startup Recovery

Desktop and headless probe enabled installations before publishing their contributions. A failed installed worker is disabled and kept in the provider store. A rejected official ZIP reports `previous_kept` when the installed generation still works. A rejected ZIP without a usable installation reports `candidate_unavailable`. The desktop collects both outcomes in the startup notice. **Continue** opens the recovered workspace. **Manage Plugins** opens Installed plugins. A fresh installation can start with any subset of matching ZIPs and enable a newly added package on the next normal startup.

The host records confirmed failures by installation and generation. An interrupted startup or a launch with `--safe-mode` pauses plugin activation while the core opens. Confirmed failures are reconciled with the saved registry. Unconfirmed packages retain their saved choices. If the host cannot save a disablement, the affected package stays paused for that launch and the dialog shows the save error. Start normally to resume checks. [Startup implementation](../../../src/framework/plugins/startup.go) · [Startup and lifecycle mind map](../mindmaps/plugin-registration.mmd)

## Scoped MCP and Events

`gasset.framework.catalog` returns active contributions and the registry revision. `provider_details` reports the selected host's inventory, origin, saved `enabled`, effective `active`, `activation_allowed`, generations, and installation IDs. With administration, it also returns startup recovery, any `refresh_notices`, and pending cleanup. Headless readiness includes the same startup report when present. A refresh notice carries `id`, `name`, `reason`, and `disposition`. [MCP host](mcp-host.md) · [Provider tool schemas](../../../src/framework/automation/providers.go)

The administration grant exposes `install_provider`, `set_provider_enabled`, `remove_provider`, and `retry_provider_cleanup`. Select an `archive` path on the host that installs it. Toggle with `id`, `generation`, and `enabled`. Remove with `id` and `generation`. The result reports whether the external installation was removed and whether cleanup is pending. Retry cleanup with `provider_id` and `installation_id`.

Opt in a private worker action to become a workspace tool with `commands`. A registered command appears as `gasset.plugin.<package-id>.<command-id>`. The caller supplies a bounded `data` object and the host supplies the granted workspace ID. Commands declaring `writes` require a write grant. The host rechecks the active generation at dispatch. Staging, capability, and subscription actions stay on the private worker connection. [Command dispatch](../../../src/framework/automation/plugin_commands.go)

A subscription to `workspace.catalog.changed` receives the workspace ID, catalog generation and revision, and mount-relative change hints. Oversized batches request a refresh. The host coalesces catalog changes and checks activation and scope before delivering. Retirement withdraws contributions, closes admission, and drains admitted writes through their owning services. [Catalog events](../../../src/framework/plugins/events.go) · [Dispatch diagram](../class-diagrams/plugin-registration-dispatch.mmd)

The package cutover is tracked in [#95](https://github.com/lcgamedevelop/GAsset/issues/95).
