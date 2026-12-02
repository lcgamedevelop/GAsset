# Common Thumbnails

The `image-thumbnails` provider generates raster previews for JPEG, PNG, BMP, GIF, WebP, TIFF, and ICO. The artboards provider registers SVG rendering. A workspace's visible rows request thumbnails through the shared service. The service hashes input and rendering parameters and reuses completed artifacts. [Provider manifest](../../../../src/framework/plugins/manifest.go) · [Thumbnail service](../../../../src/framework/thumbnails/service.go)

## Formats

JPEG recognizes `.jpg` and `.jpeg`. TIFF recognizes `.tif` and `.tiff`. The ICO reader chooses a valid layer near the requested size and can decode PNG or supported bitmap layers. [Image decoding](../../../../src/framework/media/images.go) · [ICO](../../../../src/framework/media/ico.go)

Mermaid and UI Preview thumbnails use local browser rendering and the bundled document viewer. Their content and render parameters determine artifact reuse. [Headless rendering](../building.md#headless-document-thumbnails)

## Plugin Settings

**Settings → Documents and thumbnails → Image thumbnails** controls format switches, thumbnail size mode, and source and decode limits. The settings writer publishes application-wide changes. Use `gasset.framework.thumbnail.common.settings`, `set_settings`, and `reset_settings` under the same prefix. Limits and settings are declared in [common settings](../../../../src/framework/thumbnails/common_settings.go).

Use `gasset.framework.resource.thumbnail_providers` to inspect enabled candidates for an extension. The workspace grant exposes `request_thumbnail` and `read_thumbnail` for indexed assets and bounded artifact reads. [Thumbnail tools](../../../../src/framework/automation/thumbnails.go)

Check transparent rasters, representative ICO layers, malformed inputs, and visible thumbnails before and after a format switch. Verify cache cleanup separately from source files. [Cache](../filesystem.md#scanning-monitoring-and-cache)
