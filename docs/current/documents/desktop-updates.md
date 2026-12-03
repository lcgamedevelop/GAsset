# Update a Desktop Installation

Split releases provide a host, runtime ZIP, asset ZIP, and plugin ZIPs for the selected channel and target. Application preferences shows the running version and the instruction to obtain the matching release files. [Build targets](building.md#build-targets) · [Downloads](https://github.com/lcgamedevelop/GAsset/releases)

## Manual Update

Close desktop and headless processes using the installation. Verify the selected files with `SHA256SUMS`. Replace the host and extract the runtime and assets into the same installation folder. Put the desired target ZIPs in `plugins/`. Keep the state directory and use the same launch arguments when restarting. A working installed plugin keeps its previous generation if the replacement candidate fails. [Installed layout](building.md#build-targets) · [Plugin lifecycle](plugin-boundaries.md#lifecycle)

Stable and development use separate installation folders and default profiles. On macOS, put companion files beside the `.app`. On Linux, run the release's installer with the download directory and channel. Installation paths and the state directory remain separate. [Release inventory](releasing.md#split-downloads)

## Desktop MCP

An authenticated local desktop application grant with administration can read `gasset.framework.application.update_status`. Split installations report `enabled: false` and `phase: unavailable`. The existing `check_for_updates` and `install_update` operations report that in-app updates are unavailable for a split installation. Earlier releases that carry a configured MyGo update feed retain their signed checks and restart behavior. Move from an earlier package to a split release with the same manual installation procedure. [Update handlers](../../../src/app/desktop/updates.go) · [Tool registration](../../../src/framework/automation/desktop_updates.go)

## Acceptance

Verify the matching release files for each tested target and start desktop or headless from the expected installation layout. Upgrade a profile with a disabled plugin and existing workspace data. Verify that the saved choices and catalog remain in its state directory. Run stable and development side by side and verify channel and architecture mismatch detection. [Delivery acceptance](testing.md#release-acceptance)
