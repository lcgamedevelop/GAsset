# MCP Host and Version Control

GAsset serves a host catalog and independently opened workspace scopes. Start a headless host, open a remote workspace in the desktop, or use the desktop's loopback MCP connection. Version Control uses the same Git and SVN workspace command handlers in each mode. [Build and run](building.md#headless-mcp) · [Runtime diagram](../class-diagrams/mcp-host-git.mmd) · [Version Control](plugins/version-control.md)

## Connect and Open a Workspace

An empty host can serve its application catalog. Use `tools/list` on `/mcp` to discover host commands. An administrator can register a workspace and its host-side directories. A grant restricted by `--workspace` opens that named workspace only. Each open workspace has a generation. Closing a workspace retires its generation and its view sessions. Other workspaces and the host listener continue serving their requests.

| Host command | Input | Result |
| --- | --- | --- |
| `gasset.framework.workspace.list` | Empty object | Visible registrations, open state, and MCP paths |
| `gasset.framework.workspace.add` | `name` and `mounts` on the host | A saved workspace ID and its MCP path. Requires unrestricted administration. |
| `gasset.framework.workspace.open` | `workspace_id` | Current workspace generation, its name, and `mcp_path` |
| `gasset.framework.workspace.close` | `workspace_id` | Closed state. Available to headless administration grants. |

Use the returned `mcp_path` with the same authenticated origin for a standard workspace MCP connection. GAsset clients also send the workspace ID and generation on the main endpoint. Each request carries its bearer. The remote client uses the configured HTTP or HTTPS address and checks the discovered server, account, and startup identity. HTTPS also validates the TLS certificate. Headless starts a network HTTP listener only with explicit `--allow-http`. The desktop starts its local loopback listener within the desktop process. It shares the persistent state-directory identity and credential loader with the headless entry point. [Host routes](../../../src/framework/automation/host_server.go) · [Local target](../../../src/app/desktop/mcp_target.go) · [Remote client](../../../src/framework/remote/client.go)

The scoped `gasset.framework.resource.browse` tool accepts an optional `sort` object with a `field` of `name`, `type`, `size`, or `modified`, plus `descending` and `foldersFirst` flags. Sorting applies before pagination. Without `sort`, the tool uses name order and the existing `folders_first` parameter. The page reports `sortable` when the host supports the sort object. A page with `new_folder` supports `file_action` with `action: "new-folder"`, `destinationRoot`, a mount-relative `destinationFolder` (empty for the mount root), and `name`. The headless host rejects protected paths and returns the existing file operation receipt.

Eligible browse entries include `asset_id` and `revision`. Writable callers pass these values as `sourceId` and `sourceRevision` to `file_action` when renaming, deleting, copying, or moving. The host validates the source, rejects a stale revision, and returns an undo token when the operation supports it. Pass the token to `file_undo` in the same workspace.

## OpenSSH SFTP

A Linux headless host accepts `--sftp-config` with a JSON object containing `address` (SSH host and port), `host_key` (the existing SSH service's OpenSSH public host key), `ca_key_file` (a private key for the SFTP-only CA), `admission_directory`, `slot_root`, `drain_command`, and `slots` (1–64). Optional `ssh_credential_validity_days` defaults to 365. Use absolute, physical paths for provisioned directories. Keep the admission directory separate from application state and readable only by the GAsset service and its OpenSSH admission command.

Provision dedicated `gasset-sftp-1` through `gasset-sftp-N` OS accounts on the existing SSH service. Limit this CA and the admission command to those accounts, disable other access methods and forwarding, and chroot each account with `ChrootDirectory` at `slot_root/%u`. The administrator provisions each `transfer` directory so the GAsset service can manage the payload and the slot can access the file without replacing directory entries. Apply a storage quota to the slot filesystem. Use the root-owned GAsset executable with `AuthorizedPrincipalsCommand` arguments `--sftp-authorize-slot=<admission_directory> %u %k`. Run the command with access to the private admission records. It binds the certificate to a current slot lease and forces a restricted SFTP command, with read-only mode on downloads. The configured drain executable receives the dedicated slot username and must return success only when pending logins and live sessions for that slot have ended. Validate the provisioned configuration with the installed OpenSSH service before enabling it.

Use the `gasset.framework.transfer.` prefix on either authenticated MCP scheme. `sftp_issue_credential` signs a tool `public_key`. `sftp_download_begin` accepts `root_id`, `path`, `public_key`, and optional `tree`. For a writable grant, `sftp_upload_begin` accepts `root_id`, `directory`, `name`, `bytes`, `sha256`, `public_key`, and optional `tree` and `keep_both`. Both return a transfer ID, slot username, SSH address, host key, size, and digest. File data goes through SFTP at `/transfer/payload`. A tree uses the shared bounded archive format.

The desktop stores its private tool key and SSH host pin in the platform credential store. HTTP MCP requires the administrator-provisioned SSH host entry in the user's OpenSSH `known_hosts` file before accepting a transfer. HTTPS MCP can enroll the pin from the authenticated server response. `sftp_upload_commit` seals, verifies, and publishes the file through the shared file service, then returns the receipt. [Host configuration](../../../src/framework/automation/sftp_slots.go) · [SFTP tools](../../../src/framework/automation/sftp_transfers.go)

Resumable leases return `resumable: true`. An upload can call `sftp_upload_confirm_prefix` with `transfer_id`, `next_offset`, and `sha256` while the SSH file handle remains open. The host saves the acknowledged prefix before replying. `sftp_upload_checkpoint` checks the drained slot for recovery within an active workspace session. `sftp_download_resume` reauthorizes the active download slot within that session. `sftp_pause` releases the slot and retains recovery state. `sftp_cancel` releases the slot and removes the saved checkpoints.

For a new slot after reconnect or restart, call `sftp_resume` with the original `transfer_id` and tool `public_key`. Uploads resume at the returned `next_offset` after checking `prefix_sha256` against the saved wire file. Downloads also send the local `next_offset` and prefix `sha256` for verification against the original wire snapshot. The host rechecks the account, grant, mounted location, and source or replacement proof. Recovery staging is retained for up to 24 hours. [Server checkpoints](../../../src/framework/automation/sftp_recovery.go) · [Client checkpoints](../../../src/framework/remote/sftp_recovery.go)

Use the SFTP transfer ID as `request_id` for `gasset.framework.operation.get` to retrieve a committed upload's saved receipt after reconnecting or restarting the server. The host persists its account ID independently of the bearer so rotation preserves receipt ownership.

For mixed drops and folder comparison, `sftp_compare_target` takes a granted `root_id`, `directory`, and one `name`. It returns target existence, kind, file bytes, and SHA-256 from the actual mounted destination. A directory digest covers sorted relative paths, entry types, and file content, including empty directories. Use `kind_only` for existence and type without hashing the subtree. The desktop skips identical items, compares the children of differing same-name folders, and checks its selected source again before transferring it.

`sftp_directory_identity` accepts `root_id` and `directory` and returns a physical directory identity. Pass it as `directory_identity` to `sftp_upload_begin` or folder creation through `file_action` to bind the target parent. A folder creation with this check returns the new directory's identity. For a regular-file replacement, supply `target_sha256` with the expected existing digest and send the new bytes through the resulting lease. Publication rechecks the expected digest and returns an undo token after verifying the new file. If the file is present and the receipt reports `publication_pending`, call `file_retry` with its `operation_id` to finish the journal.

For compressed transfers, `bytes` and `sha256` describe the original file or archive. A nonzero `gzip_bytes` describes the wire size. Upload callers can pass it to `sftp_upload_begin`. Download callers opt in with `compress` and inspect the returned `gzip_bytes`. Checkpoint offsets and prefix digests describe the wire representation. The receiver bounds decompression by the declared original size before verifying the original digest.

An upload with `batch: true` and `tree: true` carries the configured range of small regular files. The optional `members` manifest gives each file's `path` relative to `directory`, its parent `directory_identity`, and `target_sha256` when replacing an existing file. Archive headers use the same relative paths. Sum of member path bytes is limited to 24 KiB. Without the manifest, all members belong to the named directory. Commit returns `batch.items` with a receipt or problem for each file. For a manifest upload, each item's `member` identifies its path within the archive. The transfer ID retrieves this result through `operation.get` after a lost response.

`sftp_download_batch_begin` accepts a granted `root_id`, `directory`, tool `public_key`, and `items` with `name`, `asset_id`, and `revision` within the configured batch count. Each `name` is a file path relative to `directory` within the same 24 KiB combined path limit. The returned SFTP lease serves one archive. The desktop verifies every member against the confirmed plan before publication and checks the physical identity of its local parent. Directory comparison uses browse catalog revisions to detect a listing that changed while paging.

For cross-server copy, pass the browse entry's `asset_id` and `revision` to `sftp_download_begin`. Use the returned snapshot size and digest for the destination lease. To move a regular file or folder with a writable source grant, also pass `move: true`. After the verified destination commit succeeds, call `sftp_move_finalize` with the original source transfer ID. The source file service rechecks content and records a recoverable deletion. The directory proof covers files, relative paths, and empty folders. Query its durable receipt with `operation.get` using `move-` followed by the source transfer ID.

## Transfer Settings

An administrator can read `transfer_policy`, `transfer_policy_revision`, and `transfer_policy_defaults` through `gasset.framework.server.status`. Save through `gasset.framework.server.set_transfer_policy` with that revision as `revision` and the complete `policy` object. A stale revision rejects the edit. The desktop updates **Settings → Tools and connections → Server settings** while the page is open. The host persists the policy under its state directory. Optional `transfer_policy` in the SFTP provisioning JSON supplies the server defaults. Workspace clients discover the active fields and their `revision` with `gasset.framework.transfer.sftp_policy`. Send that revision as `policy_revision` to new SFTP transfer admissions and comparisons. Existing resumable leases and server sync plans retain the policy with which they were created.

| Field | Default | Applies to |
| --- | --- | --- |
| `compression_min_bytes` | 16 MiB | File or archive size at which to try gzip |
| `small_file_max_bytes` | 64 KiB | Maximum bytes per small file |
| `small_batch_min_files` | 128 | Minimum files to group or try small-file compression |
| `small_batch_max_files` | 256 | Maximum members in one small-file archive |
| `compression_min_savings_percent` | 5 | Minimum savings to keep gzip |
| `file_max_bytes` | 1 GiB | Maximum bytes in a single file transfer |
| `archive_max_bytes` | 1 GiB | Maximum bytes in an uncompressed archive |
| `comparison_max_entries` | 2,000,000 | Maximum observations in a server-side comparison |
| `checkpoint_bytes` | 64 MiB | Interval for durable upload and download checkpoints |

Byte settings are expressed in bytes in MCP. A file or archive limit can reach 1 TiB. A small file can be up to 1 MiB, with 2–256 batch members and a checkpoint interval of 1 MiB–1 GiB. Server-side comparisons accept up to 10,000,000 observations. [Policy validation](../../../src/framework/library/transfer_policy.go)

## Server-Side Directory Sync

Run these commands at the host MCP endpoint under `gasset.framework.sync.`. A folder contains `workspace_id`, `generation`, `root_id`, and `directory`. The endpoint can open eligible workspaces again after restart and revalidates the original locations, policy and permission scope.

| Tool | Input | Result |
| --- | --- | --- |
| `plan` | `source` and `destination` folders on this host | Starts comparison and returns `plan_id` and state |
| `status`, `list` | `plan_id` for status or an empty object for list | Scan progress, grouped counts, coverage, bytes and outcomes, or up to eight recent plans |
| `plan_page` | `plan_id` and optional `cursor`, `limit`, `comparison` | Ordered relative paths with comparison and any per-item receipt, plus the next cursor |
| `run` | `plan_id` and optional `keep_both` on first run | Applies the plan or continues incomplete work under a writable grant |
| `pause`, `cancel` | `plan_id` | Releases pending work and retains committed receipts |

Pages default to 100 entries and allow up to 512. Plans record new, updated, identical, conflicting, case-conflicting, destination-only, and unchecked entries. The plan retains destination-only content. `transfer_bytes` estimates new and updated content. Add `keep_both_bytes` when retaining an extra copy of eligible conflicted files. Confirmed common digests distinguish one-sided updates from conflicts during later comparisons. An unchanged destination and matching source are verified before publishing a planned update. The task restarts from recorded outcomes and uses the shared file service for exclusive writes and undo.

Use `gasset.framework.task.list` for the active comparison and execution attempts visible to the current grant. Each run or resume has a distinct attempt ID. The sync tools keep the plan ID, comparison and receipts across attempts. [Live task tools](task-center.md#runtime-and-mcp)

For an individual copy or move between workspaces, call `gasset.framework.file.workspace_transfer` with the two folders, the source `asset_id` and `revision`, `action` (`copy` or `move`), a `request_id`, and optional `keep_both`. A same-volume move preserves the original file identity. Across volumes the host verifies the published copy before recovering the source. The result includes the available operation and undo tokens and identifies pending source cleanup. For a native cross-workspace move, `gasset.framework.file.workspace_move_undo` requires both original folder scopes and the `operation_id`.

## Desktop and Terminal

Use the host switcher to connect to a resource server and open a granted workspace. Files and Version Control use that connection. The Version Control entry follows the host's contribution catalog. If the provider is disabled or removed while its page is open, the workspace returns to Files on the next discovery refresh. **Settings → Plugins → Installed plugins** shows the selected host's packages. An administration grant enables lifecycle actions there. [Remote Git routing](../../../src/app/desktop/remote_git.go) · [Plugin lifecycle](plugin-boundaries.md#lifecycle)

Open the terminal dock and press **MCP** to add a session. Enter `tools` in the workspace or `tools --host` for the application catalog. Call a full tool ID with `call TOOL JSON` or `call --host TOOL JSON`. Each new call captures the current site and workspace. Existing calls return to their original terminal tab with the selected target shown in the output. Local shell tabs use the configured operating system shell. [Terminal guide](workspace-terminal.md) · [Git workspace artboard](../design/38-mcp-git-workspace.uipreview)

The same commands run without a window through `--mcp`.

```sh
gasset --mcp http://127.0.0.1:9080/mcp --token-file /srv/gasset/state/headless-token \
  --workspace WORKSPACE_ID call gasset.git.status '{"repo_id":"REPOSITORY_ID"}'
```

`gasset.framework.view.open` returns a `view_session_id`, and `view.state` and `view.close` take that ID under the same workspace grant. View sessions expire after 30 minutes idle, with up to 128 open views per grant and workspace generation. Version Control project selection uses the provided logical view. Each MCP terminal tab opens its own logical view when needed. The repository registrations remain shared within the workspace. A workspace close retires its view sessions. Provider removal invalidates view state owned by the retired activation generation. [Logical views](../../../src/framework/library/view_sessions.go)

The local desktop application scope also exposes signed update status, check, and installation through `call --host`. Installation requires the version returned by the update check and may restart the desktop. [Desktop update commands](desktop-updates.md#desktop-mcp)

## Logical Files Views and Reviewed Paste

Use `gasset.framework.view.open` on a workspace to start an independent Files view. Use the same ID for its related calls. The options use mounted root IDs and relative paths. Use an empty `directory` for the root itself. A Files view stores its location, filters, navigation history, selection, and preview reference. Preview holds the file identity for the caller to use with the existing provider read or thumbnail tools.

| Tool under `gasset.framework.view.files.` | Input and result |
| --- | --- |
| `update` | Pass `view_session_id`, the current `revision`, and the fields to change. `location` takes `root_id` and `directory`. `history` accepts `back` or `forward`. `filters` replaces the search, type, extension, sort, and hidden options. `selection` and `preview` take `asset_id` and `revision` from browse or `list_assets`, or an empty object to clear. `reveal` opens the asset's parent, clears search and type filters, and selects it. |
| `browse` | Pass `view_session_id` and optional `offset` and `limit`. Returns the page of entries with indexed asset revisions and the view revision. Local browse can return matched counts and directory totals. |
| `clipboard` | Pass the view ID and `action` of `read`, `copy`, `cut`, or `clear`. Changes take the current view `revision`. Copy and cut use the current selection or an explicit `source` with its asset ID and revision. |
| `paste_preview` | Pass the view ID and current `revision`. Uses the clipboard and current folder. Supply `destination` to use another granted directory. An indexed drop can supply `source` and `action` of `copy` or `move`. Returns the pinned source, destination, conflict flag, available decisions, and preview ID. |
| `paste_confirm` | Pass the view ID, `preview_id`, a unique `request_id`, and an offered `decision`. A free name offers `apply` or `skip`. A conflict offers `keep_both` or `skip`. Returns the state and any file operation and undo receipt. |
| `paste_cancel` | Pass the view ID and `preview_id` to release the review. |

Read the current view after `stale_view`. History retains up to 32 locations. Browse returns up to 100 entries per page. Hidden and ignored browsing is available to the local desktop grant. Clipboard and paste tools require file writes and an active Resource explorer provider. They also work on headless hosts. The preview lasts five minutes and binds one source and destination within the workspace grant. The shared file service checks the source content, destination directory identity, and original name before publishing. A stale review requires another preview. Skip and cancel leave the files intact.

Use an ASCII request ID of 1 to 96 letters, digits, underscores, or hyphens. An identical confirmation can return the original outcome. A successful result includes a mount-relative path and an undo token. Use `gasset.framework.operation.get` with the same request ID after reconnect or restart. If the process stopped after publishing the file, the query can recover the receipt from the file journal. It reports `unknown` when there is no confirmed result. [File operations](filesystem.md#file-changes-and-recovery) · [File views class diagram](../class-diagrams/mcp-files-view.mmd)

## Git Commit Outcomes

SVN commits, Add, Update, and Switch use the same command journal. See [SVN tools and receipts](plugins/version-control.md#workspace-mcp) for the selected-path review and numeric server revision.

`gasset.git.commit` takes `repo_id`, the reviewed `revision`, `message`, and a caller-generated `request_id` of up to 96 ASCII letters, digits, underscores, or hyphens. The desktop and MCP terminal generate a request ID. The host checks the workspace and Git activation generations bound to the review before recording the request. Admission binds the request ID to the account, tool, target, and input digest. Repeating identical input with that ID retrieves the saved outcome while the generations remain current. Reusing the ID for different input returns `request_conflict`. The Git worker checks the reviewed staged state before writing under the workspace's source-write coordination.

Call `gasset.framework.operation.get` on the original host with `request_id` after a response is lost. The result includes its state, target, admission generations, and any available Git receipt. Completed outcomes are kept in the workspace catalog and can be read under the same account after Git is disabled or uninstalled and after the host restarts. A request interrupted before its outcome was saved can report `unknown`. Inspect the repository before a fresh commit in that case. [Journal](../../../src/framework/library/command_journal.go) · [Git review and commit](plugins/git.md)

A completed request can have `effects: "failed"` when Git failed and the observed checkout and index still match the reviewed state. Its `diagnostic` contains Git's error. After resolving the error, obtain a current review and use a fresh request ID.

## Verification

Run the isolated headless Git lifecycle test through application and workspace MCP. Check empty-state registration, view isolation, stale generations, duplicate commit requests, receipt lookup after restart, and Git uninstall and restoration. The MyGo UI tester covers the remote route, write permissions, terminal action, and uninstall confirmation. The Windows x64 single executable supports packaged HTTPS MCP and desktop startup with `--hidden`. [Headless test](../../../src/app/headless/mcp_git_test.go) · [UI tester](../../../src/app/desktop/mcp_ui_test.go) · [Windows build](building.md)
