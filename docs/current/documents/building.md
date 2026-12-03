# Build and Run

## Go Desktop and Headless

Install Node.js 24 and the Go version pinned in `go.mod`. Put `xz` and `tar` on the build host's PATH when preparing the Linux Production Media decoder. On Linux use `xz-utils` and install `unzip` to prepare the Windows ARM64 decoder. Run these commands from the repository root.

```sh
npm --prefix src/viewer ci
node src/build/package.mjs
```

The package command builds a complete install directory for the current target. Choose `--target` to cross-build. The host executable contains the application code and platform metadata. SQLite, Ghostty, the viewer, other application assets, and the built-in plugin ZIPs are separate files. Install `svn` on the host that owns any SVN working copies. [Package script](../../../src/build/package.mjs) · [Plugin archive build](../../../src/build/prepare-providers.mjs) · [Version Control](plugins/version-control.md)

## Local Component Builds

```sh
node src/build/package.mjs --target windows-amd64 --component plugin --plugin unity
node src/build/package.mjs --target windows-amd64 --component host
node src/build/package.mjs --target windows-amd64 --component runtime
node src/build/package.mjs --target windows-amd64 --component assets
```

Use the plugin ID from the official roster or its manifest. A plugin build compiles its worker and writes just its target ZIP. Replace the matching ZIP under `plugins/` and restart the existing host. A host build runs the pinned MyGo tool in private staging and publishes only the host files. The native runtime and application resource entries refresh `runtime/` or `assets/` respectively. Use the actual Go imports and resource dependencies for edits shared by multiple components. `npm --prefix src/viewer run build` prepares the runtime, viewer assets, and plugin fixtures for source runs and Go tests under `build/development-layout/`. [Component build](../../../src/build/component-build.mjs) · [Testing](testing.md)

## Reuse Build Artifacts

Prefer one build artifact for each set of component inputs, target platform and architecture, release channel, and build options. Before building again, check the existing host and its matching companion files. Reuse a matching installation for local desktop and headless checks, MCP artboard exports, and repeated acceptance runs. Give each run its own isolated state directory when it needs different settings or fixtures.

Use a new build when a required input or target changes, or when the matching artifact is unavailable. Package and CI checks use the exact candidate and targets required by their workflows. Record the reused artifact path in the existing validation notes. Save the evidence from a temporary build under `build/`, then clear the temporary build when its checks are finished. [Testing and acceptance](testing.md) · [Release workflow](releasing.md#build-and-publish)

## Build Targets

| Platform | Targets | Delivery |
| --- | --- | --- |
| Windows | `windows-amd64`, `windows-arm64` | Target-qualified host EXE and separate ZIP files. Place `GAsset.exe` or `GAsset Dev.exe` beside the extracted directories. |
| macOS | `darwin-amd64`, `darwin-arm64` | Host TAR.GZ and separate ZIP files. Place the extracted `.app` beside `runtime/`, `assets/`, and `plugins/`. |
| Linux | `linux-amd64`, `linux-arm64` | Host TAR.GZ and separate ZIP files. Use `sh install.sh <download-directory> [stable\|development]` with `tar`, `unzip`, `sha256sum`, and `flock` available. |

Find local stable packages under `build/go-port-packages/<target>/`. A local preview uses `--channel development --dev-build <number>` and writes to `build/go-port-packages/dev/<target>/`. For a release download, extract the matching runtime and assets ZIPs into the host folder, then place each desired plugin ZIP in `plugins/`. Close programs sharing the installation before replacing the host or its companion files. Confirm downloads with `SHA256SUMS`. [Release inventory](releasing.md#split-downloads)

The host reads companion files from its resolved install folder. Windows loads a digest-checked cache copy of each required installed DLL. The source files remain required even with a warm cache. Workspace catalogs live under `<state-dir>/catalogs/`. The host installs validated workers under `<state-dir>/providers/`. Keep the stable and preview installations and profiles separate. Use `--state-dir` for isolated runs and `--safe-mode` to pause plugin activation. Linux desktop use requires GTK 3 and WebKitGTK 4.1 or 4.0. [Workspace terminal](workspace-terminal.md) · [Startup recovery](plugin-boundaries.md#startup-recovery) · [MyGo platform requirements](https://github.com/egoist/mygo/tree/v0.10.0#supported-platforms)

**GAsset Development Release** builds previews on demand from `dev`. **GAsset Stable Release** runs after a verified `dev` promotion into `main` and accepts a manual dispatch from `main` for a retry or hotfix. Both build six targets on the team's Linux self-hosted runner. The Debian job container supplies Pango/Cairo for native tests and Chromium for document rendering. The runner requires Docker. Developer ID signing and notarization for macOS bundles require their own credentials and tooling. [Headless document thumbnails](#headless-document-thumbnails) · [Release workflows](releasing.md#build-and-publish)

## Headless MCP

Use the package executable for the `gasset` command in the examples on this page.

```sh
gasset --headless --state-dir ./build/headless/state \
  --mount ./assets --workspace Assets \
  --listen 127.0.0.1:9080 --ready-file ./build/headless/ready.json
```

Use the workspace name or ID with `--workspace` to restrict the grant. Repeat `--mount` to register multiple roots on first startup. To start empty, omit both and pass `--allow-admin` to register the first workspace through MCP. Pass `--allow-writes` for workspace mutations and `--allow-admin` for host and provider administration. The default listener is loopback with an assigned port. For a network listener, supply `--tls-cert` and `--tls-key` for HTTPS or explicitly pass `--allow-http` for cleartext HTTP. Both schemes require the MCP Key.

The readiness record contains the application MCP URL, host and startup IDs, and the scoped URL when startup opens a workspace. Read the bearer from `<state-dir>/headless-token` or the configured `--token-file`. Keep the token file accessible to the intended host account. Desktop **Settings → Tools and connections → Automation and MCP** can open a separate local MCP grant for the active workspace. [Headless entry point](../../../src/main.go) · [MCP host and CLI](mcp-host.md)

### Headless transfers

Add a server's HTTP or HTTPS MCP address and key under **Settings → Tools and connections → Remote connections**. Edit the saved profile there to update its key. The host switcher in the sidebar footer shows **Local** or the active server name. Open it to connect, disconnect, or choose a granted workspace from a server. The menu marks the current host and offers **Local** to return to this computer. Browse, search, sort, and filter by exact extension in its authorized mounted directories. With a writable grant, create a folder or use the file row menu to rename or delete. Choose **Copy** or **Cut**, then **Paste** in a granted folder in either workspace on the same host. In the current connection, use **Undo** in the destination workspace to reverse a journaled same-volume move. After reconnecting, the saved token remains usable through MCP with the two current workspace generations. [Host switcher](../../../src/app/desktop/host_switcher.go) · [Remote Files](../../../src/app/desktop/remote.go)

For operations between different configured SFTP servers, choose **Copy** for a regular file or folder, or **Cut** with a writable source grant. Paste relays data through the desktop between separately authorized SFTP endpoints. The destination verifies and publishes its copy before the source server checks and recoverably removes an unchanged item. Source recovery uses the original server's undo token. [Remote file mutations](../../../src/app/desktop/remote_mutations.go)

The remote list offers file and folder downloads. A writable grant also offers uploads. On an SFTP server with target comparison, drop up to 256 files and folders onto a folder row or the current directory. Review the fixed destination, item statuses, and estimated file bytes. Identical items are skipped. The comparison descends into differing same-name folders. Choose **Keep both** to transfer conflicting items with a new name. Use the task center to return to the review or see results after switching locations. Legacy servers accept one file or folder at a time. Downloads preserve existing destinations and verify the complete file or folder before publication. [Upload confirmation](../../../src/app/desktop/remote_upload_batch.go)

In the selected resource server's **Settings → Tools and connections → Server settings**, view the automatically updated host details and edit **Transfer settings** with an administration Key. Upload and download read the same saved settings. The defaults try gzip at 16 MiB or 128 small files and require at least 5 percent savings. A small file is up to 64 KiB, and a batch holds up to 256. Eligible new or updated files in different subdirectories can share one SFTP transfer. Each member keeps its relative path and receives its own outcome. [Transfer settings and limits](mcp-host.md#transfer-settings)

Use **Compare local folder** in the upload menu to send changes to the current remote directory. Use **Compare for download** to compare the current remote directory with a local folder. Review new, updated, identical, conflicting, destination-only, and unchecked items before transfer. Both retain destination-only items. An open local workspace stores the most recent verified common file digests for each direction. When the destination still matches its common digest, confirming the comparison updates that file in place. A destination changed after comparison fails its revision check. For conflicts, **Keep both** writes a separate file. A verified replacement on the server retains its previous version for undo.

An upload directory above the configured archive limit is compared and transferred as smaller subtrees and file batches. For comparison between a desktop folder and a remote folder, the desktop reviews up to 100,000 entries or the lower configured comparison limit. An incomplete listing or a scan that reaches the limit reports unchecked items. [Folder upload](../../../src/app/desktop/remote_upload_batch.go) · [Folder download](../../../src/app/desktop/remote_sync_download.go)

To sync two mounted folders on one resource server, open the source folder and choose **Sync → Use current folder as source**. Browse to the destination and choose **Sync → Compare source with current folder**. Review the paged comparison and estimated bytes, then choose **Start sync**. The server keeps the plan and file receipts for the original account. **Task Center** shows active comparison and sync. Reconnect with the same account and choose **Sync → Sync and recovery** to review or continue paused work. Interrupted SFTP uploads and downloads appear there with **Resume** and **Discard transfer**. [Server-side synchronization](mcp-host.md#server-side-directory-sync) · [Sync and recovery screens](../design/40-remote-file-tasks.uipreview)

When the server is provisioned with OpenSSH SFTP slots, pass `--sftp-config` to enable transfer leases on either MCP scheme. The desktop discovers the SFTP tools and transfers file and directory content over the resource server's existing SSH listener. [SFTP host provisioning and MCP tools](mcp-host.md#openssh-sftp)

Servers without SFTP configuration retain the existing chunk transfer tools on HTTPS and on the default loopback listener. An SFTP-configured server advertises the SFTP tools, and an explicit cleartext network HTTP listener omits legacy chunk tools. Legacy tools use the prefix `gasset.framework.transfer.`. Begin a file or directory download with `download_begin` or `download_tree_begin`, then call `download_read`. Writable grants also have `upload_begin`, `upload_tree_begin`, `upload_write`, and `upload_commit`. Use `cancel` to release a transfer. Transfers bind to the connection and workspace generation and check SHA-256. A chunk carries up to 128 KiB of decoded content. Regular files and uncompressed directory archives have a 1 GiB limit.

A verified upload can return an `operation_id` and `undo_token` for `file_operation_history` and `file_undo`. A post-publication error includes its written receipt. Use the same transfer ID to obtain the retained outcome. [File operations](filesystem.md#file-changes-and-recovery)

### Headless document thumbnails

Headless GAsset renders Mermaid diagrams, SVG, and `.uipreview` thumbnails in a local Chrome-compatible browser. On Linux, make `chrome-headless-shell` available or set `GASSET_RENDER_BROWSER` to an executable path. The host starts the browser on demand without a display and uses the bundled viewer code. Raster and DDS thumbnails use Go image decoding. The build puts the pinned FFmpeg executable and its notices in the target's Production Media ZIP. The media worker invokes its installed decoder on demand. [Media decoder pins and build recipes](../../../src/build/media-decoder.mjs) · [Thumbnail providers and settings](plugins/thumbnail-plugin.md)
