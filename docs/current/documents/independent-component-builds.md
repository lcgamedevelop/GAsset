# Minimal Development Builds and Separate Platform Artifacts

Developers can rebuild one host, runtime, asset set, or plugin for a selected target. Release CI builds and verifies every component for six targets. Installations use separate downloads and retain their state when the components change. [Issue #98](https://github.com/lcgamedevelop/GAsset/issues/98)

This work follows the plugin registration delivery in [#95](https://github.com/lcgamedevelop/GAsset/issues/95). The current build paths were checked on `dev` at `7509b68`.

## Previous Build Layout

- Host packaging ran the viewer build and prepared every default plugin ZIP, including the common built-in worker, the Git worker, and the target's FFmpeg decoder. [Host packaging](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/build/package.mjs#L96-L107) · [Viewer build](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/viewer/build.mjs#L1-L7) · [Plugin preparation](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/build/prepare-providers.mjs#L18-L36)
- The host embedded the target's plugin ZIPs and catalog. Every shipped plugin change required a new host artifact. [Embedded payload](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/framework/plugins/bundles/embed_windows_amd64.go#L1-L8)
- The host embedded Windows native libraries and application resources. Windows startup extracted the libraries to a cache. Workspace catalogs lived in the writable state directory. [Native runtime loading](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/app/runtimeassets/runtime.go#L19-L70) · [Catalog path](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/framework/library/catalog.go#L669-L677)

## Build Workflows

| Workflow | Build scope | Output |
| --- | --- | --- |
| Local plugin development | Select a plugin ID and the current or requested target. Compile or prepare only the inputs needed by that ZIP. Reuse the compatible local host and leave other plugin artifacts in place. | One installable plugin ZIP for the selected target. |
| Local host development | Select the host and target. Build the host code and reuse compatible runtime assets and plugin ZIPs. | One host output for the selected target. |
| Local runtime or resource development | Build or refresh the changed native library or resource set for the selected target. Reuse the compatible host and plugins. | Only the selected runtime or resource files. |
| CI packaging for development previews and stable releases | Build the complete host, runtime resources, and shipped plugin set for every supported target from the selected revision. Keep the existing Linux full suite and merge-candidate verification. | Separate host, runtime and resource files, and plugin ZIPs for each target. |

The targets are Windows, macOS, and Linux on both x64 and ARM64 (`windows-amd64`, `windows-arm64`, `darwin-amd64`, `darwin-arm64`, `linux-amd64`, and `linux-arm64`). Each plugin ZIP contains its target executable and the manifest, assets, localizations, and runtime dependencies it requires. Each target gets its own release assets. Keep `GAsset.exe` on Windows and the corresponding host output on macOS and Linux separate from plugin ZIPs and loadable runtime files. Artifact names and release inventory identify the target and component.

A plugin-only edit takes one targeted build and one ZIP replacement in a compatible installation. A resource-only edit refreshes `assets/`. Use the actual dependencies to select additional components after a shared input changes. [Build and reuse guidance](building.md)

## File Layout

- Keep executable code and standard platform metadata in the host binary. Ship native runtimes such as SQLite and Ghostty, the viewer and export resources, localization files, palettes, and other application runtime assets as files outside it. Load these files from the installed layout shared by desktop and headless. Report missing or incompatible required files with their paths and expected versions when available. [Renderer assets](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/framework/rendering/renderer.go#L26) · [Export resources](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/framework/documents/png.go#L29-L33) · [Localization files](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/app/desktop/settings.go#L18-L19) · [Palettes](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/src/framework/preferences/palettes.go#L86)
- Keep writable data in the selected state directory. Create or open the workspace SQLite files there and preserve them across host, runtime, and plugin updates. Keep generated data and caches out of the release inventory.

## Installation and Compatibility

- A fresh host finds matching optional ZIPs in `plugins/`. The official roster reserves their IDs and binds them to their permitted host contributions. The host verifies the target executable and SDK contract before activation.
- Use the same runtime for desktop and headless. Preserve installed plugin IDs, saved enablement, and settings during migration from embedded defaults. A missing or rejected optional package leaves the core usable. A failed compatible replacement attempt leaves the previous valid installation available. [Current package and lifecycle contract](https://github.com/lcgamedevelop/GAsset/blob/7509b6851aa5016a9982b3402f342a1b06487f9b/docs/current/documents/plugin-boundaries.md)
- Preview and stable releases verify the selected revision and the split artifact inventory before publication. [Release workflow](releasing.md#build-and-publish)

## Delivery Design

[Feature mind map](../mindmaps/independent-component-builds.mmd) · [Installation and refresh states](../design/independent-component-builds.uipreview) · [Installed plugins and Safe Mode](../design/plugin-registration.uipreview) · [Desktop package updates](desktop-updates.md)

[Component build and release classes](../class-diagrams/independent-component-builds.mmd) · [Installed runtime and plugin classes](../class-diagrams/installed-runtime-and-plugins.mmd)

### Build Entry Points

```sh
node src/build/package.mjs --target windows-amd64 --component plugin --plugin unity
node src/build/package.mjs --target windows-amd64 --component host
node src/build/package.mjs --target windows-amd64 --component runtime
node src/build/package.mjs --target windows-amd64 --component assets
node src/build/package.mjs --target windows-amd64
```

The last command builds a complete installation for one target, as existing packaging callers expect. The target defaults to the local OS and architecture. Channel and output options choose the existing stable or preview identity and directory. Reject unsupported targets, unknown plugin IDs, incompatible options, and missing inputs before replacing any output. Give each requested component its own staging directory and publish only its verified result. A failure leaves the previous matching output available. A complete package validates every required component and its inventory before publication.

| Component | Direct inputs | Local result and use |
| --- | --- | --- |
| Host | Host Go code, host toolchain and MyGo platform configuration | Replace the host executable or application bundle in a compatible installation after closing it. The MyGo build has an empty `frontendDist` so it cannot embed viewer output. |
| Runtime | Pinned target builds of SQLite and Ghostty, their metadata and notices | Replace the target's `runtime/` files after closing the application. |
| Assets | Viewer build, renderer and export files, core locales, palettes, fonts and the official package roster | Refresh `assets/` and reopen affected views or restart when required. The desktop bridge and headless renderer read the same installed files. |
| Plugin | One manifest, its worker entry point and imports, resources, translations, and private runtime dependencies | Stage one ZIP under `plugins/` in a compatible installation and restart to apply it. Production Media alone prepares FFmpeg. |

Each worker entry imports the feature handlers and shared protocol helpers it uses. The package builder selects its worker, verifies the target, and stages the ZIP files. Changes to a worker and its private assets can ship in that ZIP. Code imported by the host, including core bindings or document compilers, also affects the host build. [Unity worker entry](../../../src/plugins/builtin/cmd/unity/main.go) · [Registered host workspace bindings](../../../src/plugins/builtin/workspace.go) · [ZIP writer](../../../src/build/provider-bundle/main.go) · [SDK](../../../src/sdk/protocol.go)

MyGo v0.10.0 still resolves its imported native dependencies in a host build. Allow the pinned CLI's dependency cache and automatic copies in its private staging output. Point its output at that stage because MyGo replaces the entire target directory. Copy the Windows main source files into each private build stage so MyGo can write its temporary `.syso` without altering the repository source or another build. Select and verify the host-only result from that staging output. On macOS, project automatic runtime library copies out of the manual `.app` before final platform signing. On Windows and Linux, publish the executable and any host launcher metadata from the stage. Build runtime and assets ZIPs only through their component entries. [MyGo host staging](https://github.com/egoist/mygo/blob/v0.10.0/cmd/mygo/build.go) · [MyGo native staging](https://github.com/egoist/mygo/blob/v0.10.0/cmd/mygo/natives.go)

### Publication and Installation

```text
windows-amd64/
  GAsset-windows-amd64.exe
  GAsset-runtime-windows-amd64.zip
  GAsset-assets-windows-amd64.zip
  plugins/
    <plugin-id>-windows-amd64.zip
```

Use the same names with `windows-arm64` for Windows ARM64. macOS and Linux use `GAsset-host-<target>.tar.gz` for the native `.app` and Linux entry respectively, and the same target-qualified runtime, asset and per-plugin ZIP naming. GitHub Releases uploads these components as individual assets. Retain the platform and architecture in each component filename. A local build can stage the following layout directly. A manual install copies the selected host, extracts its runtime and assets ZIPs, and places the selected plugin ZIPs without extracting them.

```text
GAsset/
  GAsset.exe
  runtime/
    Sqlitecore.dll
    ghostty-vt.dll
    runtime.json
  assets/
    viewer/
    rendering/
    export/
    locales/
    builtin-palettes.json
    official-packages.json
  plugins/
    <plugin-id>-windows-amd64.zip
```

The stable Windows host lands as `GAsset.exe`. Preview uses the existing `GAsset Dev.exe` identity and its own install and state directories. Each runtime ZIP contains a top-level `runtime/` directory and its target, channel, and library metadata. The assets ZIP contains a top-level `assets/` directory and the versioned install layout and roster in `official-packages.json`. Unzip both in the same root as the Windows host. Close processes using that installation before replacing host, runtimes, or core resources. Linux uses the same layout next to the installed `gasset` or `gasset-dev` launcher target. The manual macOS layout puts `runtime/`, `assets/`, and `plugins/` next to the channel's `.app` inside its installation folder. This preserves the app bundle's code signature. Keep database files, settings, cache, and installed worker generations in the selected state and cache locations. The install and state folders have distinct ownership.

### Startup and Plugin Refresh

1. Desktop and headless resolve the install folder from the real executable. Capture one installation identity before preflight and pass it through to the runtime. Resolve the macOS bundle before selecting its resource root. Validate the layout version, channel, and platform from the installed metadata and the running host identity. Use restricted file roots and the existing `mygo.SetFrontend` FS hook to serve viewer assets. Configure the absolute native library path and call the pinned SQLite loader before opening writable state. On Windows, load a digest-checked cache copy of the installed DLL. The installed DLL must be present, compatible, and match its recorded hash. The client-only MCP and SFTP authorization entry points need no installation layout.
2. If the required layout is incomplete or a required native library is unusable, report the missing or incompatible file and target in stderr. Headless and hidden launch exit nonzero with no readiness record. Ordinary desktop launch shows the same error with `mygo.Dialog.Message` after the native application is ready and before opening a workspace. Lazy terminal initialization continues to report a missing Ghostty file in the terminal surface. Use a minimal built-in diagnostic if locale files are unavailable.
3. Read the official package roster from the trusted asset root. Its IDs and permitted core bindings do not depend on ZIP digests or versions. Reserve those IDs even if their ZIPs are absent. Read official candidates only from the matching install root and target. External ZIP installs still follow the existing review. Installation-owned files are protected from workspace and remote writes through GAsset. Reject a state-directory path that overlaps files or directories the application updater replaces. An installation folder is trusted to the same extent as its executable and native libraries.
4. Reconcile an enabled official candidate through a bounded snapshot, path and SDK validation, staging in the existing provider store, and a worker identity and action probe. Commit the candidate and retire the predecessor only after it passes. Keep existing enablement and settings. An absent optional ZIP on a fresh installation remains uninstalled and the core opens. A first valid drop-in later uses default enablement. A disabled package keeps its verified installation without starting a worker. Explicit Enable in desktop or MCP uses the same refresh and probe and can use the verified predecessor if the candidate is rejected. If a ZIP is absent or rejected, retain an installed generation that still passes validation and probe. Safe Mode skips activation and refresh and leaves saved choices available.
5. Keep candidate refresh outcomes separate from installed-worker failures. A rejected candidate reports either `previous_kept` or `candidate_unavailable` through the existing desktop startup notice, headless readiness and authorized provider details. Refresh notices do not enter the interrupted-start failure journal. A confirmed failure of an installed generation still uses the current disablement and recovery path. The desktop keeps the Origin column and Manage plugins and Continue actions. A fresh installation without optional ZIPs opens without a blocking plugin error. A missing Ghostty DLL is reported on opening the terminal, while core startup still succeeds.
6. Use the nonblocking installation guard on all six targets. Admit writable state under the same identity checked at preflight. Hold the shared guard until each bounded file read or ZIP snapshot completes. Serve the viewer from seekable file snapshots to preserve range requests. Probe a ZIP's staged worker after the installed file closes. The Linux installer takes the exclusive guard while publishing the files. Profiles that encounter a concurrent replacement or a changed executable report retry or restart. Installed provider generations read from state.

[Host entry](../../../src/main.go) · [Runtime layout](../../../src/app/runtimeassets/layout.go) · [Runtime assets](../../../src/app/runtimeassets/runtime.go) · [Plugin startup](../../../src/framework/plugins/startup.go) · [Worker validation](../../../src/framework/plugins/package_lifecycle.go) · [Startup recovery](plugin-boundaries.md#startup-recovery)

### CI and Split Updates

The pull request, stable promotion, hotfix, and manual preview events keep their source validation and documentation-only filters. Preview and stable packaging build every shipped component for all six targets from the exact verified source snapshot. The runner's release receipt records channel, version, source revision, target, component, filename, and SHA-256. Verify the complete receipt and all pages of GitHub release assets before publication. A previous attempt can be reused when its full output verifies. [Release workflow](releasing.md#build-and-publish) · [Runner assembly](../../../.github/workflows/go-ci.yml#L118-L147) · [Topic cleanup](development.md#post-merge-branch-cleanup)

Update by replacing the matching host, runtime, resource, and plugin files from the channel's split downloads. Keep the existing profile. macOS keeps the required companion directories beside the `.app`. Linux installs the matching split files and launcher with `install.sh`. The Software updates section reports the running version and directs users to the release files. [Current updates](desktop-updates.md) · [Linux installer](../../../src/build/install-linux.sh)

## Verification

| Check | Observed result |
| --- | --- |
| Small local builds | All four selectors wrote only their selected component into a fresh output directory. With warm caches on Windows x64, a full build took 9.89 seconds and a Unity build took 0.89 seconds. The command trace contains the Unity worker build. The hashes and modification times of 314 other files matched. The invalid component request failed. |
| Packaged Windows x64 | Built version `0.1.1` from the local #98 changes based on `7509b68`. Hidden desktop and headless ran with isolated state from an unrelated working directory. Headless activated nine providers, created the workspace catalog under state, and generated a Mermaid thumbnail from the external renderer. |
| Startup and rollback | A core-only package launched normally. The first Explorer ZIP activated when added. A corrupt replacement kept its installation ID and generation, reported `previous_kept`, and left the installed-failure journal clear. A missing SQLite DLL exited before state creation even after the cache had been populated. |
| Migration and channels | Migrating a real legacy package's profile preserved the workspace, catalog entry, and disabled Unity generation. Explicit Enable installed the split worker. A separate preview profile opened with nine providers. A preview host rejected stable assets before state creation. |
| Desktop notice | MyGo's UI tester exercised the refresh notice and Continue action. The notice uses the artboard's columns, matching ZIP instruction, and Previous installation kept result. The required-file diagnostic uses the system dialog on an ordinary desktop launch. |
| Six-target inventory | The local release layout build produced Windows, macOS, and Linux on x64 and ARM64. Each target has its matching host, runtime, asset set, and nine plugin ZIPs. Host Go build metadata, runtime digests, and the official roster matched the targets. Release verification tests covered the split inventory, channel, and changed or missing assets. |
| Test status | Release tests and MyGo vet passed. The Windows Go suite had one failure in `TestGitWorkspaceKeepsBackAndProjectActionsAtTerminalMinimum`. The same row-height discrepancy reproduced on `7509b68`. The suite passed with that case excluded. |

The Mermaid sources and startup artboards were checked with the project's renderer. Local package evidence is stored under `build/independent-component-builds/`. Native trials on the other five targets and live runner publication remain open. [Platform acceptance](../../plans/documents/split-package-platform-acceptance.md)

## Review Record

| Review | Finding | Design revision |
| --- | --- | --- |
| Product and interaction | Optional absence and a rejected candidate must leave a working core or predecessor available. The current notice uses failure outcomes. | Keep reservation and installation independent. Add refresh notices outside the installed-failure journal, reuse the current controls, and show required-file errors before workspace startup. |
| Architecture and contracts | MyGo stages its native libraries and Windows resources internally. External reads have to stay with the executable admitted at startup. | Project the host from private staging and publish runtime, assets, and plugins on their own. Use one guarded layout across preflight, viewer reads and ZIP snapshots. Keep the Linux read guard separate from update capability. |
| Acceptance | Output hashes alone cannot prove selective builds. Migration and failed replacements need identity checks across restart. | Check the actual commands executed, use a worker-only behavior change, record comparable build times, and verify the prior installation, settings and tool calls after failed builds, updates and commits. |
