# On-Demand Resource Thumbnails

[GitHub issue #92](https://github.com/lcgamedevelop/GAsset/issues/92)

Design v1 has completed the step 2 reviews and is the implementation handoff for issue #92. [Artboards](../design/on-demand-resource-thumbnails.uipreview) · [Feature mind map](../mindmaps/on-demand-resource-thumbnails.mmd) · [Host class diagram](../class-diagrams/on-demand-thumbnail-host.mmd) · [Delivery class diagram](../class-diagrams/on-demand-thumbnail-delivery.mmd)

## User Outcome

Files shows a recognizable preview of the asset's own content when a thumbnail is requested. Common production art, texture, audio, and video formats are a primary deliverable. A type icon supplies the immediate appearance while the requested preview is pending or unavailable. Existing raster, vector, and document previews retain their current supported entry points.

The local Files grid already requests image thumbnails on workers. The remote Files page currently draws the generic file icon. The shared service caches PNGs and reports a rendering task on a miss. Its current cache identity includes the workspace, mount, resource ID, and path. An identical copy at a different path therefore has a separate cached thumbnail. [Local grid](../../../src/app/desktop/files.go) · [Remote Files](../../../src/app/desktop/remote.go) · [Thumbnail service](../../../src/framework/thumbnails/service.go)

## Framework and Plugin Responsibilities

- The SDK exposes one thumbnail provider capability. Plugins declare their resource types and supply the inspection, decoding, processing, and rendering behavior for those types. The preview output is a bounded still image derived from the requested asset. Record the inputs and provider recipe version that affect it. [Provider contract](../../../src/sdk/protocol.go) · [Built-in registration](../../../src/framework/plugins/manifest.go)
- The shared thumbnail service owns admission, asynchronous scheduling, cancellation, cache identity and storage, output validation, source revision checks, and authorization. Format-specific behavior belongs in providers under `src/plugins/`. Both desktop and headless call the shared service. [Architecture constraints](../../current/documents/architecture-constraints.md) · [Shared service](../../../src/framework/thumbnails/service.go)
- A local view reads its host's cached image. A remote view requests the authorized asset from the server. The server shares the same generation and cache logic and returns the PNG. The desktop obtains status and bytes through the existing workspace operation boundary. Keep current tool callers working when defining the pending and ready response contract. [Remote thumbnail operations](../../../src/framework/automation/thumbnails.go)

## Demand and Task Center

1. Only a visible content preview or an explicit thumbnail read creates demand. Workspace scans, index updates, application startup, and directory listings perform classification and listing work. Test actual viewport intersection before admitting built cells, including MyGo overscan. A visible miss waits 150 ms before it is queued. An explicit preview read enters the queue immediately.
2. Load a usable cached image through the asynchronous read path. For a miss, return a pending state and schedule preparation and rendering on host workers. Coalesce simultaneous requests. When the last demand leaves, drop queued work or cancel its running worker. A still-visible duplicate can continue using the shared job.
3. Register every admitted generation job with the existing Live Task Center. Show its owning host and target, queued or rendering phase, progress when available, and cancellation. Connected clients use the server's task feed. A cache hit creates no generation task. Finishing releases the active row and publishes the resulting image or preview error through the requesting view. [Live Task Center](../../current/documents/task-center.md) · [Task registry](../../../src/framework/tasks)
4. Keep the file browsable if its preview fails, is cancelled, or cannot be decoded. Show a recoverable reason in the preview or inspector and retry on explicit demand or a changed source or provider. Rebuild invalidates the affected cache entries for the next demand. [Thumbnail cache](../../current/documents/filesystem.md#scanning-monitoring-and-cache)
5. Viewport release, switching pages, and closing File Information release only their own demand. Other visible duplicates and waiting API callers sustain the render. Task Center Cancel cancels the requesting scope's demand. Host administration can cancel the shared job. Affected requests show Cancelled, and repainting the same asset and revision preserves that state until explicit Retry or a changed request identity.
6. A shared render occupies one host task record. Project one authorized target and an eligible action per observer through the existing task list and stop entry points. Route scoped stop to the matching demands and keep the render's global Stopping state for final or administrative cancellation. If the initiating workspace or worker scope retires, fence the old attempt and drain it. Reuse a surviving verified alias for a new attempt under the same job record.

## Files Interactions

- The local grid uses the content rectangle above the file name. Each visible item starts with its type icon. A cache hit fills the rectangle. A pending request can display its phase when it remains pending. Keep the filename, keyboard selection, file menu, and hit target in place as the content arrives. In search results a path caption distinguishes copies. The file information panel can make an explicit request for the selected resource.
- Remote Files offers Details and Thumbnails in the existing toolbar, with Details as the default. The view preserves selection, current path, search, filters, sort or server order, and pagination. Selecting a file enables Info. Use Info or the file menu to open File Information from either presentation. Reuse the local split panel and compact in-place presentation. Close, Back, or Escape restores focus to the selected item and returns to the same page. A host or page change releases its views and rejects late results. A server without the required capability keeps Details usable. Use server type IDs where available for icons, with a recognized extension or generic fallback for other rows.
- A cancelled or retryable preview displays a type icon and a status. File Information offers a retry action for that resource. A permanent failure such as an unsupported codec displays its reason. A reconnect, source change, successful provider update, or explicit retry starts a fresh inquiry when the preview is in demand. Offscreen rows and superseded selection revisions release their requests.
- Reuse the Task Center idle, active, and cancellation controls. Show queued work once admitted and connect local or remote rows to the owning host. A completed job hands its image or error to the view and leaves the active table.

### Preview Motion

| State | Visible tile or File Information |
| --- | --- |
| Checking or queued | Show the type icon. Add Queued when an admitted request waits for a worker. |
| Generating preview | Show a rotating ring in the preview area and the Generating preview label. Use indeterminate progress until a provider reports a reliable total. |
| Syncing preview | On a remote client, show a download glyph and a progress bar driven by received PNG bytes. Fill the bar smoothly when the reported total is known. |
| Ready | Replace the placeholder with the fitted PNG in the same rectangle. Preserve the focus, selection, and accessible file name. |
| Cancelled or failed | Keep the type icon and show the reason. File Information provides Retry for recoverable states. |

Use existing MyGo controls, timed frames only while the indicator is visible, and a fixed indicator and text when reduced motion applies. The remote server's rendering row remains in Task Center while it works. The desktop's Syncing preview indicator shows transfer of the finished PNG. It clears after byte validation and image decoding.

## Content Reuse

Map an authorized resource and its current revision to a content-based artifact. Derive the artifact identity from source bytes and other inputs that affect the rendered image, including relevant dependencies, the provider's rendering recipe version, and the canonical output settings. File path, resource ID, and view size are lookup or presentation data. An identical copy at another path or mount on the same host reuses one PNG and one render. Changing the preview inputs generates a fresh artifact when next requested.

Each path keeps its own scoped resource reference. Recheck its current revision and access before returning a shared artifact. Reuse physical bytes safely across authorized references within a host. Each remote server owns its cache. The client can reuse an authorized received PNG while its source identity and revision remain current. Scale the canonical image for grid, inspector, and other thumbnail surfaces.

The reference identifies the workspace, mount, indexed asset ID, normalized mounted path, source revision, and rendition. Compare the combined identity. Source revisions can match across different assets. Authorize each alias before attaching demand or leasing identical bytes. Keep job snapshots and publication fenced by the provider, workspace generation, and active policy.

## Retention and Disk Use

Extend **Settings → Performance and maintenance → Cache and cleanup** with two positive whole-day retention values, measured from the last successful authorized use or initial publication. Start with 30 days for generated thumbnails on each host and 7 days for downloaded thumbnails on each desktop. A lower value reclaims stale PNGs sooner and may require another generation or download on the next use. A higher value improves reuse and retains unused files longer. Existing settings load the new defaults while keeping their saved quota and cleanup preferences. Headless administration updates the generated policy through the same cache settings contract. [Current settings](../../current/documents/settings.md) · [Cache policy](../../../src/framework/thumbnails/policy.go)

Persist validated received PNGs locally. Bind each entry to the server identity, account ID, grant revision, workspace ID, mounted asset identity and path, resource revision, and rendition. Serve warm bytes under a matching current authorized browse scope. Invalidate view bindings when identity, grant, or workspace access changes. Re-request expired results on demand. A shorter saved lifetime applies to existing entries. Expiry never starts preview work.

Sweep the owned cache stores on startup and the existing maintenance interval, even with quota-based automatic cleanup off. Include entries from closed workspaces and disconnected profiles. Skip active reading and staging leases and recheck them before deletion. Legacy unindexed PNGs use the previous last-use file timestamp and age out from the owned workspace directories. Later demand fills the new index. [Current cache and maintenance](../../../src/framework/thumbnails/maintenance.go)

Count generated physical storage once per artifact and enforce each workspace quota against the unique PNGs referenced there. Bound the receiving desktop's downloaded store with the configured quota and current per-store item and PNG byte limits. Bound concurrent staging by the worker and delivery lease limits. Report each store's usage. When persistence cannot admit a valid result, the live request can still display its verified bytes.

Each store serializes publication, pinning and eviction. Publish a checked staged file by same-volume rename, then commit its indexed references. Repair orphan files and missing references on startup. Workspace Clean and Rebuild select that workspace's reference set and respect other scopes and outstanding leases. Rebuild invalidates selected references and delivery keys. A later request can rebind an identical live object or generate one on a miss. Cache operations affect derived data. Preserve saved retention values when an older administration request omits the new optional day fields. [Cache tool contract](../../../src/framework/automation/cache.go)

## Provider Contract

Extend the existing SDK `preview` capability with an optional typed plan action paired with the existing action for render. The capability advertises its types and both registered action names. An existing declaration without the plan action still routes through inspection. Use one exact owner generation for Plan and Render. Plan returns a stable recipe version and input references. Render receives authorized snapshots, canonical output settings, and a host-assigned, rooted staging slot. It writes one bounded regular PNG and returns bounded result metadata. Keep bytes in host-controlled storage and use the existing worker protocol for metadata and cancellation. The host verifies the slot identity, output bounds, active generation, and input revisions before publication. Keep the output slot separate from mounted assets. [Current SDK and worker frame](../../../src/sdk/protocol.go) · [Provider host](../../../src/framework/plugins/host.go)

Adapt registered raster, vector, document, and sidecar previews to the same service. Preserve per-resource inspection metadata and the `GetDocumentCover` and `GetDiagram` wrappers. Keep Common Thumbnails settings and document cover render options. Files uses a canonical 256 px bound in Automatic and Large and 128 px in Small. Scale presentation from the canonical image. In Automatic, a legacy 128 px reader gets a bounded delivery image derived from that cache entry. A deliberate settings or document-palette change produces a different requested rendition lazily. [Current settings](../../../src/framework/thumbnails/common_settings.go) · [Document calls](../../../src/app/desktop/metadata.go)

The host resolves each path and checks the existing processing rules before using a saved reference. A valid hit serves the saved PNG. A miss snapshots only requested inputs, hashes each role's bytes, and resolves one content key before admitting a renderer. The key includes provider and recipe identity, relevant ordered input digests, and canonical output settings. Cache reads hold a lease. A scoped requester can browse, cancel, or retry using the existing authorization. Keep shared jobs alive only while an authorized participant remains. A shared Task Center row exposes only target data authorized to its observer.

## Local and Remote Request Contract

The local desktop consumes state changes on its window thread. Pending states cover checking, queued, and rendering. Remote delivery adds syncing from the first byte request until the verified PNG can be displayed. Terminal states are ready, cancelled, retryable failure, and unavailable. Each update carries the requesting view and source revision. Superseded views discard late updates.

Evolve `request_thumbnail` in place. A new async request sends `id`, `bounds`, `async`, and the browse `revision`. A poll sends the returned `ticket`, and a release sends the ticket with `release` enabled. Ticket operations use the already bound input only. Poll coalesces per session and observes the existing attempt. A release or an expired client lease retires that demand. Cap pending tickets by the current host admission budget and idle expiry. Bind live tickets and delivery keys to startup, account, grant revision, and workspace generation. Check the exact allowed mount and visible path at request, poll, release, and read.

The reply adds state, phase, and a request ticket while pending. Ready retains `key` and `bytes` and includes an opaque preview revision. A desktop with a saved PNG can supply that preview revision for a conditional request. The server validates the current resource, grant, provider recipe and activation, processing policy, output settings, and known dependency revisions. If they match, return Unchanged and let the client read its cached bytes. Otherwise resolve new demand on the shared path. Local cache reads apply the same revision, provider, and policy checks to aliases. Old callers keep the awaited `key` and `bytes` result and errors through the same scheduler. Remote Files checks the async fields and read tool in workspace discovery before enabling the mode.

Keep `read_thumbnail` as the bounded `key`, `offset`, and `limit` read. Pin an exact immutable payload for a bounded delivery lease. Each chunk checks the bound grant and current alias markers, within the existing 64 KiB raw limit. The scoped delivery key expires after release or idle timeout. Keep a bounded completion grace for retried chunk reads. Reuse the verified source and dependency snapshot while its revision markers remain current. The desktop verifies the whole PNG, byte count, and current binding before publishing. A partial, cancelled, or superseded transfer loses its staging file. Warm local bytes avoid another transfer when the server confirms the revision. [Current workspace operations](../../../src/framework/automation/thumbnails.go) · [Remote browse identity](../../../src/framework/remote/client.go)

## Initial Format Coverage

These groups are part of the first release scope. The fixture column proposes the minimum representative inputs for design review. Record exact variants and package targets demonstrated by the fixtures before publishing a support claim.

| Resource | Still preview | Proposed fixture baseline |
| --- | --- | --- |
| Photoshop `.psd` | Composite artwork with transparency | Layered and transparent samples, including an embedded composite. Record the outcome for a layered file saved without the compatibility composite. [Adobe format guidance](https://helpx.adobe.com/photoshop/desktop/save-and-export/export-files-to-different-formats/image-file-formats-supported-in-photoshop.html) |
| Targa `.tga` | Texture pixels with alpha and orientation preserved | 24-bit and 32-bit true color, uncompressed and RLE |
| DirectDraw Surface `.dds` | Decoded 2D texture from a deterministic mip level | Uncompressed RGBA and representative BC1, BC3, BC5, and BC7 textures, including alpha and normal maps. [DDS format guide](https://learn.microsoft.com/en-us/windows/win32/direct3ddds/dx-graphics-dds-pguide) |
| OpenEXR `.exr` and Radiance `.hdr` | Tone-mapped still image | RGB or RGBA OpenEXR and a Radiance environment image with visible highlight detail. [OpenEXR format introduction](https://openexr.com/en/latest/TechnicalIntroduction.html) |
| Audio | Waveform image | WAV and AIFF PCM, MP3, FLAC, Ogg Vorbis, Ogg Opus, AAC in `.m4a`, and raw `.aac` |
| Video | Representative decoded video frame | MP4 and MOV with H.264, WebM with VP8 and VP9, MKV with H.264, and AVI with MJPEG. Record container and codec together. [Media format reference](https://ffmpeg.org/ffmpeg-formats.html) |

Use a pinned FFmpeg helper as the first candidate for TGA, EXR, Radiance HDR, audio waveforms, and video stills. Use a bounded sample window for waveforms and frame selection. Verify each required demuxer, decoder, and output on the exact distributed build. Evaluate a PSD provider that reads the compatibility composite and can compose common layers for samples without that composite. Evaluate a DDS provider with BC7 support and bounded mip decoding. FFmpeg's format listing establishes candidate coverage. Confirm exact variants with fixtures, using a specialized provider where required. [FFmpeg format support](https://ffmpeg.org/general.html) · [FFmpeg preview filters](https://ffmpeg.org/ffmpeg-filters.html) · [PSD candidate](https://github.com/oov/psd) · [BC decoder candidate](https://github.com/iOrange/bcdec)

Package native helpers as pinned, target-specific assets for the six Windows, macOS, and Linux x64 and ARM64 release targets. Invoke them through the isolated provider and keep Go builds on the repository's `CGO_ENABLED=0` path. Record source, build options, checksums, package size, and required notices before distribution. Validate each target's advertised capabilities against its package and verify license obligations against the bundled build. [Build and release targets](../../current/documents/building.md) · [FFmpeg distribution guidance](https://ffmpeg.org/legal.html)

## Acceptance

- Open and scan a fresh workspace containing supported assets without requesting content previews. Confirm that indexing generates zero thumbnail jobs and zero cached PNGs. Open the Files thumbnail surface and verify delayed generation only for visible assets. Scroll quickly away and verify that unused pending work is dropped.
- Open two different files of the same type and compare their PNGs with each original. Open identical copies from different directories or mounts concurrently. Confirm one rendering task, one stored PNG, and multiple resource references. Reopen the files and confirm cache reuse. Change one copy or one relevant preview dependency and verify that the new version gets a different image.
- Request each media fixture through local and remote Files. Verify correct aspect ratio, orientation and alpha where applicable, HDR highlight detail, an audio waveform, and a representative video frame. Verify files with corrupt content, unsupported variants, and budget exhaustion retain a usable file item and an accurate failure state.
- Observe pending and active thumbnail work in Live Task Center for the local host and a connected server. Exercise cancellation, shared demand, and restart or retry. Verify that slow media previews leave navigation responsive and that remote reads validate the requesting workspace and obtain thumbnail bytes.
- Distinguish Generating preview from Syncing preview in dark and light palettes, with accessible labels and reduced motion. Verify byte progress, interrupted download, explicit retry, and late responses after host or selection changes.
- Advance the test clock across both retention values. Verify warm reuse, shortening either value, expiry with quota cleanup disabled, lease deferral, and cleanup for closed scopes. Verify that a downloaded hit reads locally, a download miss can reuse a server PNG, and expiry triggers neither a decoder nor a download until the next request.
- Exercise the normal Windows x64 package with isolated desktop and headless state. Record support and package verification by format and platform, including the decoder and licensing decisions for any bundled dependency. Keep raw evidence in ignored `build/`. [Build and test workflow](../../current/documents/testing.md)

## Design Review

The product and interaction review checked local and remote entry points, offscreen demand, cancellation, and failure. Its revisions distinguish actual viewport intersection from overscan, preserve explicit cancellation across repaints, add the remote Info and compact Back paths, and show unsupported content and corresponding task cancellation. The artboards and mind map also cover the requested generation and download effects and both retention controls.

The independent architecture review added exact resource and grant bindings, conditional warm-cache validation, immutable chunk leases, scoped task projections and worker handoff, and expiry and migration rules for both stores. The provider contract preserves existing inspection and document callers. The fixture review ties media coverage to the actual packaged decoders.

The acceptance review mapped local and remote demand, status changes, failure and retry, duplicate paths, and retention controls to the artboards and class responsibilities. It pairs visual comparison with cache counts, task records, and a controlled expiry clock. Use design v1 and its fixture matrix for step 3.

## Implementation and Delivery Sequence

1. Step 3 implementation builds the shared SDK, host scheduling, content identity, cache retention, and Task Center control. Route current formats through that path, integrate the production providers, and connect local and remote Files, status effects, and Cache and cleanup.
2. Step 4 feature acceptance verifies the local and headless paths, source and grant changes, disk cleanup, and the fixture matrix. Compare the real UI with the artboards and mind map. Run focused cases, the full Go suite, MyGo vet, and repository documentation checks.
3. Step 5 package acceptance uses the source-matched Windows x64 package for isolated local and remote tests. Record provider activation, rendered outputs, retention smoke checks, and coverage by tested platform. Promote the accepted requirement, maps, diagrams, and artboards to their corresponding `docs/current/` locations after acceptance. [Implementation workflow](../../../.agents/skills/gasset-implement/SKILL.md)

Use local private configuration for the authorized remote acceptance target. Keep test results and sanitized fixtures in the ignored evidence directory.
