# Resource Types

The provider host classifies indexed entries by the registered type definitions, extensions, optional content header, and workspace-specific Unity project context. Files with no recognized type remain browseable under their extension. Browse filters use current catalog type IDs. Disabling a provider withdraws its type and preview contribution. [Classifier](../../../src/framework/plugins/manifest.go) · [File browsing](filesystem.md#browsing-and-statistics)

Files resolves contributed artwork from the enabled provider and type ID recorded for each item. The framework's base artwork covers files and folders. [Icon contract](plugin-boundaries.md#resource-type-icons)

| Provider | Files |
| --- | --- |
| Class Diagrams and Mind Maps | `.mmd` and `.mermaid` with the corresponding Mermaid source header. The viewers also support indexed Markdown diagram blocks |
| UI Preview | `.uipreview` artboards and SVG |
| Common Thumbnails | JPEG, PNG, BMP, GIF, WebP, TIFF, and ICO |
| Unity | Unity assets and project-aware types registered by the Unity provider |
| DCC | Blender, FBX, and USD family files |

Find format details in the [documentation index](../../README.md) and provider contracts in [Plugin Packages and Ownership](plugin-boundaries.md).
