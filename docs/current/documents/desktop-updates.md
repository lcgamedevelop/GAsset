# Signed Desktop Updates

Signed Windows, macOS, and Linux packages can update in the application. MyGo v0.10.0 compares versions, downloads and verifies each update, and replaces the application within its installation. GAsset and GAsset Dev have distinct application identities, default profiles, and fixed update channels. [MyGo updates](https://github.com/egoist/mygo/blob/v0.10.0/docs/updates.md) · [Release rules](releasing.md)

## Interaction

Open **Settings → Application preferences → General → Software updates**. Choose **Check for updates** to read the installed application's fixed channel. The section shows the running version, the result of the check, and any newer version with its release notes. An unsigned build or an installation without the required folder access shows an availability message.

Use **Install and restart** after reviewing the available version. Resolve an unsaved palette draft before installation. The same section shows progress and errors, including after navigating away and back. A failed check offers **Retry**, and a failed installation retains the checked version for another attempt. GAsset drains work, closes workspace and provider scopes, and releases its profile before relaunching with the original arguments. If a palette draft holds up restart, select **Restart now** after resolving it. Minimizing keeps the update running. An ordinary quit cancels pending work and waits for the worker to finish.

[Settings and update states](../design/50-desktop-updates.uipreview) · [Class diagram](../class-diagrams/desktop-updates.mmd) · [Desktop handlers](../../../src/app/desktop/updates.go)

## Authority and State

The desktop owns the candidate returned by the MyGo release check. Workers check capability, read release metadata, and install updates. Results pass through `Window.Update`. The install handler compares the expected version with the checked candidate. Desktop and headless profiles share a per-user installation lock. An embedded provider launch acquires shared access and verifies the profile's original executable identity. Installation takes exclusive access through exit, and a failed installation releases the lock. MyGo verifies the payload before replacing the Windows files or staging the macOS bundle. A pending macOS bundle blocks other launches and updates through the helper's post-exit swap. [Installation guard](../../../src/framework/host/installation.go) · [Provider host](../../../src/framework/plugins/host.go)

Keep `GAsset.exe` and `GAsset Dev.exe` in their separate installation folders. Put each macOS bundle in a writable location. Install Linux tarballs into their per-user application directories through the matching `install.sh`. MyGo also needs write access to the parent directory for staging. Use manual replacement after closing an unsigned or headless installation. [Installation paths](building.md#build-targets)

If a system interruption leaves a staged macOS bundle, close the applications using that installation and verify that the MyGo helper has stopped. Move the staging directory named in the error out of the application's folder before retrying.

## Desktop MCP

The desktop's authenticated loopback application grant exposes the same operations as Settings. Use the application scope with administration access.

| Command under `gasset.framework.application.` | Parameters and result |
| --- | --- |
| `update_status` | No arguments. Reads the running version and the current operation. |
| `check_for_updates` | No arguments. Starts a background check and returns its status. A pending check shares the operation already in progress. |
| `install_update` | `version` is the expected version from the check. Acknowledges admission before starting installation or completing a pending restart. |

Results carry `enabled`, `current_version`, `phase`, and, when present, `available_version`, `notes`, `downloaded`, `total`, and `error`. Progress counts use bytes. Phases are `unavailable`, `idle`, `checking`, `current`, `available`, `installing`, `restart_required`, and `failed`. A changed candidate, another active installation, or an unsaved palette draft can reject admission. Workspace grants and headless hosts omit these tools. [MCP registration](../../../src/framework/automation/desktop_updates.go)

## Packaging

The packaging script stages MyGo's application name, identifier, version, and feed for the selected channel. Signed GAsset packages use the stable `v` release feed. Signed GAsset Dev packages enable prerelease lookup on the independent `dev-v` feed at `lcgamedevelop/GAsset`. Windows has a standalone user download and a separate signed update archive with MyGo's installed-file layout. The macOS and Linux signed archives also serve as their manual downloads. [Signed packaging](building.md#signed-desktop-packages) · [Publishing](releasing.md#signed-desktop-updates)

## Acceptance

- Use the native tester to verify both locales, unavailable builds, available notes, the install and restart actions, and duplicate-operation admission.
- Use an isolated profile and an authenticated desktop MCP client to verify discovery, status changes, and acknowledgement. Confirm that workspace grants and headless hosts omit the commands.
- On Windows, macOS, and Linux, run both installations side by side. Verify distinct default profiles, test check and restart from an earlier signed build in each channel, and confirm that the other installation and profile survive the update. Verify rejection of an invalid signature.
