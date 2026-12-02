# Resource Thumbnails

A visible thumbnail tile creates preview demand after it intersects the Files viewport. A cache miss waits 150 ms before starting preparation. Opening File Information or making an explicit MCP request starts immediately. File indexing and Details browsing do not render previews. Local Files uses its Grid view. Remote Files opens in Details and offers **Thumbnails** when the server advertises the asynchronous request and PNG read tools. File Information opens from either remote presentation and returns focus to the selected file on close. [Files and cache](../filesystem.md#scanning-monitoring-and-cache) · [Thumbnail service](../../../../src/framework/thumbnails/service.go)

A tile displays a type icon while checking, a queued caption while waiting for a renderer, and a rotating indicator while generating. Reduced motion uses a fixed indicator. Remote transfer uses a download glyph and byte progress. A ready image fits the same rectangle. A failed preview keeps the resource accessible and File Information shows a reason. Use **Retry preview** for a recoverable failure or cancellation. [Task Center](../task-center.md)

## Formats

| Provider | Resource | Preview and verified fixture variants |
| --- | --- | --- |
| Common images | JPEG, PNG, BMP, GIF, WebP, TIFF, ICO | Raster still. ICO chooses an eligible layer near the output size. |
| Documents | SVG, Mermaid diagrams, UI Preview artboards | Browser-rendered covers with the existing document rendering settings. |
| Production Media | PSD | Merged composite with alpha. Flat 8-bit RGB layers with normal compositing are also supported when the merged image is absent. |
| Production Media | TGA | 24-bit and 32-bit true color with orientation and alpha. The fixtures cover raw and RLE encoding. |
| Production Media | DDS | Largest mip of a 2D texture. The fixtures cover RGBA, BC1, BC3, BC5, and BC7. |
| Production Media | EXR, HDR | Tone-mapped still with scene-linear highlight detail. The fixtures cover RGB half, RGBA float scanline EXR, and Radiance RGBE. |
| Production Media | Audio | Waveform from up to 12 seconds. The fixtures cover WAV and AIFF PCM, MP3, FLAC, Ogg Vorbis and Opus, M4A AAC, and raw AAC. |
| Production Media | Video | Representative frame from the first 12 decoded frames, with display orientation. The fixtures cover MP4, MOV, and MKV H.264, WebM VP8 and VP9, and AVI MJPEG. |

Existing Unity and DCC inspection and sidecar previews use the same demand pipeline. The packaged decoder and the bundled provider determine which variants can render. [Provider registry](../../../../src/framework/plugins/manifest.go) · [Build and notices](../building.md#headless-document-thumbnails) · [Third-party notices](../../../../THIRD_PARTY_NOTICES.md)

## Cache and Scheduling

The framework checks the mounted file, provider generation, processing rules, and current revision. It stores a scoped reference for each resource and reuses one PNG and one active render for matching source bytes, dependencies, recipe, and canonical settings on the same host. File paths and IDs identify references. Each reference has its own authority and inspection metadata. A cached reference is checked again before reuse or delivery. [Host store](../../../../src/framework/thumbnails/store.go) · [Source verification](../../../../src/framework/thumbnails/source.go)

One shared render creates one row on its executing host. Cache hits and checking states create no rendering rows. Leaving a tile or closing its view releases that demand. Cancel affects the workspace and caller shown in Task Center. Another authorized demand can sustain the same job. A surviving alias can take over if the initiating workspace closes. [Task Center](../task-center.md) · [Content scheduler](../../../../src/framework/thumbnails/scheduler.go)

The host keeps generated PNGs and references under `cache/thumbnails/generated/`. The connected desktop stores validated server PNGs under `cache/thumbnails/downloaded/`, bound to the server, account, grant, workspace, resource reference, and preview revision. A warm remote view asks the server to confirm its revision before showing local bytes.

**Settings → Performance and maintenance → Cache and cleanup** controls generated retention (30 days by default) and downloaded retention (7 days by default). Both values are whole days from last authorized use. Startup and periodic maintenance expire closed-scope entries and skip leased bytes. Expiry creates no preview work. **Rebuild Cache** invalidates the selected workspace's references for later demand. Shared content used by another workspace remains available. [Settings](../settings.md) · [Workspace cache](../filesystem.md#scanning-monitoring-and-cache)

**Settings → Documents and thumbnails → Image thumbnails** controls common-format switches, output size, source byte and decoded pixel limits. Automatic and Large render a canonical 256 px image. Small renders 128 px. Automatic can downscale a legacy 128 px request from that same cache entry. Files scales the PNG for presentation. [Common settings](../../../../src/framework/thumbnails/common_settings.go)

## MCP

- `gasset.framework.resource.thumbnail_providers` lists enabled preview candidates for an extension. The common settings tools under `gasset.framework.thumbnail.common` read, save, and reset image settings.
- `request_thumbnail` accepts legacy `{id, bounds}` and waits for `key` and `bytes`. For asynchronous use, send `id`, `bounds` (128 or 256), `async: true`, and the current browse `revision`. A visible tile can add `visible: true` to apply the demand delay.
- Poll with `{ticket}`. A pending reply reports `checking`, `queued`, or `rendering`. Ready replies include `key`, `bytes`, and the opaque `preview_revision`. The server returns `unchanged` if the authorized current preview matches `known_preview_revision`. Terminal states also include `cancelled`, `failed`, and `unavailable`.
- `read_thumbnail` takes `key`, `offset`, and a raw-byte `limit` up to 65,536. It returns base64 `data` and `end`. Delivery pins one verified PNG of at most 1 MiB. A key remains bound to the current caller, workspace, provider, and file revision. A completed read allows a short grace period for retries.
- Release with `{ticket, release: true}`. Tickets expire after 30 seconds idle, and the live host admits at most 64. A workspace closure or source change invalidates its tickets and delivery keys.
- `gasset.framework.cache.settings` reports quota, cleanup interval, and both retention values. Host administration uses `gasset.framework.cache.configure` to apply them. Old configuration callers can omit the new retention fields.

[Workspace tools](../../../../src/framework/automation/thumbnails.go) · [Request and chunk types](../../../../src/framework/thumbnails/contract.go) · [Remote client](../../../../src/framework/remote/thumbnails.go)

## Provider Capability

A thumbnail provider declares `thumbnail` for its resource types and a render action. The framework stages the source and any ordered dependencies from the optional `planAction`. That action returns a recipe ID and role/path pairs relative to the selected mount. The SDK passes the staged inputs, rendition, limits, and output slot to the isolated provider. The provider writes one bounded PNG into the existing slot and returns its byte count. The framework validates the file identity, size, dimensions, and PNG before publishing. [SDK types](../../../../src/sdk/thumbnails.go) · [Package contract](../plugin-boundaries.md)

## Acceptance

Compare transparent artwork, texture orientation and alpha, HDR highlight levels, audio amplitude changes, and video rotation against representative inputs. Exercise cold and warm requests, cross-mount aliases, actual viewport movement, cancel and retry, partial reads, changed revisions, and generated and downloaded retention. Use isolated state in the packaged desktop and headless host. [Testing](../testing.md)

[Feature map](../../mindmaps/on-demand-resource-thumbnails.mmd) · [Host model](../../class-diagrams/on-demand-thumbnail-host.mmd) · [Delivery model](../../class-diagrams/on-demand-thumbnail-delivery.mmd) · [Files, Task Center, and retention artboards](../../design/55-on-demand-resource-thumbnails.uipreview) · [Requirement #92](https://github.com/lcgamedevelop/GAsset/issues/92)
