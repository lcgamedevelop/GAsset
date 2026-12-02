# Plugin Packages and Ownership

The host owns installation, activation, type classification, contribution lookup, and retirement. Providers own particular formats or capabilities. Desktop and headless open the same package registry. Providers operate under workspace scopes and current generations. [Plugin host](../../../src/framework/plugins/host.go) · [Class diagram](../class-diagrams/plugin-boundaries.mmd)

## Package and SDK

The [Go SDK](../../../src/sdk/protocol.go) declares protocol 1 manifests, resource types, tool names, preview requests, and response types. An external ZIP has a root `manifest.json` and executable paths keyed by `GOOS/GOARCH`. Its manifest declares stable package ID, version, supported actions, optional type definitions, preview capabilities, and collection contributions. The host validates archive paths, limits, manifest structure, executable availability, and advertised actions before activation. [Validation](../../../src/framework/plugins/manifest.go)

Version Control and external packages run their executables from `providers/<plugin ID>/<installation ID>/`. The other built-in workers use GAsset's `--provider` mode. Both run bounded MCP stdio. The host supplies the resolved scope, and the workspace owns file authority and published results. Version Control retains the `git` ID and its repository view. Replacements declare the complete Git worker action contract. Packages declaring the SVN action group also expose SVN tools. [Bundled worker build](../../../src/build/prepare-providers.mjs) · [Version Control](plugins/version-control.md)

## Resource Type Icons

Set the optional `icon` field on an entry in `types` to a package-relative SVG, PNG, or JPEG file. For example, the type `material` can declare `"icon": "icons/material.svg"` and include that regular file in its ZIP. The SDK and `provider_details` use the same manifest field. Type IDs with artwork must be unambiguous within a package. Multiple types may reference the same file.

The host validates declared icon paths and artwork before activation. Artwork may be up to 4 MiB. Bitmap edges may be up to 2048 px. SVG icons use the custom icon element and reference limits. Install and update publish decoded artwork with the package. Restart reloads installed artwork from its provider directory. Disable and remove withdraw the contribution. Missing or unreadable installed artwork leaves the file icon available for that type. Built-in packages declare icons from embedded resources. [Artwork validation](../../../src/framework/media/icon_artwork.go) · [Resource registry](../../../src/framework/plugins/resource_icons.go) · [Files icons](icons.md#resource-type-icons)

## Lifecycle

The optional `compare` capability lets a type provider select the presentation for revision-bound resources. The shared registry applies the same type and activation checks as other provider capabilities. [Comparison contract](git-resource-comparison.md#type-providers-and-snapshots)

Startup upgrades installed bundled workers when the new bundle adds the SVN action group, as well as workers that require the earlier Git compatibility upgrades. The package keeps its enabled state, and the registry retires the previous installation. Custom replacements continue to use their declared actions.

Install and update from local Settings or the administration grant. The host stages and probes the package before activation. If validation fails, the installed package remains available. The installation ID names its directory. A separate activation generation identifies active contributions and scoped worker calls. Lifecycle requests that change an installed instance check that generation.

Disable keeps the installation directory and withdraws its contributions. Uninstall withdraws the registration and journals the exact directory for cleanup after the worker drains. The host publishes the saved registry revision with the activation changes. Busy directories report `cleanup_pending` and can be retried by installation ID. Restart restores the saved registry and retries cleanup. Use **Restore Built-in** to explicitly reinstall a bundled package. Saved source files and receipts belong to their workspaces. [Registry and worker calls](../../../src/framework/plugins/host.go) · [Installation and cleanup](../../../src/framework/plugins/package_lifecycle.go)

Open **Settings → Plugins → Installed plugins** to manage packages on the selected host. The administration grant exposes `provider_details`, `install_provider`, `set_provider_enabled`, `remove_provider`, `retry_provider_cleanup`, and `restore_bundled_provider`. `provider_details` reports activation generations and installation IDs. `remove_provider` returns the committed removal and cleanup status. [Provider tools](../../../src/framework/automation/providers.go) · [Host MCP](mcp-host.md)

Built-in plugins use the same localized names in the workspace sidebar and the installed packages list. The resource explorer appears as **Files**. The Version Control project list shows the backend as Git or SVN in either locale. Settings displays external packages using their manifest names.
