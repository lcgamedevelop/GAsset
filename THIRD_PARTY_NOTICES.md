# Third-Party Notices

GAsset distributes third-party code, native runtimes, and artwork under their respective terms. The dependency manifests identify the versions used to build the desktop, headless host, and bundled Git worker. [Go modules](go.mod) · [Viewer lockfile](src/viewer/package-lock.json)

| Component | Source and terms |
| --- | --- |
| MyGo desktop framework and bundled native bindings | [MyGo v0.10.0 license](https://github.com/egoist/mygo/blob/v0.10.0/LICENSE) |
| SQLite and its native MyGo wrapper | [SQLite copyright and public domain notice](https://sqlite.org/copyright.html) · [MyGo license](https://github.com/egoist/mygo/blob/v0.10.0/LICENSE) |
| Ghostty terminal runtime | [Ghostty source and license](https://github.com/ghostty-org/ghostty/blob/main/LICENSE) · [Pinned runtime manifest](https://github.com/egoist/mygo/blob/v0.10.0/plugins/terminal/mygo-plugin.json) |
| Mermaid, tidy-tree layout, DOMPurify, D3 Selection, and D3 Zoom | [Viewer dependency versions](src/viewer/package.json) · [Viewer dependency sources](src/viewer/package-lock.json) |
| GAsset Diagram subsets of Noto Sans SC and KR | [Font provenance](src/viewer/fonts/README.md) · [SIL Open Font License](src/viewer/fonts/OFL.txt) |
| Inter | [Inter font license](src/viewer/fonts/LICENSE-Inter.txt) |
| Lucide glyphs from CUI | [Glyph provenance](src/plugins/builtin/artboard/resources/README.md) · [ISC license](src/plugins/builtin/artboard/resources/LICENSE-Lucide.txt) |
| FFmpeg, supplied as a separate decoder executable | [Pinned archives, sources, and corresponding build recipes](src/build/media-decoder.mjs) · [LGPL 2.1 text](src/plugins/builtin/previewmedia/COPYING.LGPLv2.1). The installed decoder directory includes the exact upstream notices, package hashes, and source references. |
| DDS decoder | [dds-go v1.0.0](https://github.com/kaiser-chris/dds-go/tree/v1.0.0) · [MIT license](https://github.com/kaiser-chris/dds-go/blob/v1.0.0/LICENSE) |

For each release, prepare the license notices from its actual package contents. Inspect compiled Go modules with `go version -m`, viewer dependencies using the pinned lockfile and bundle inputs, and native downloads using the MyGo manifests. Retain the copyright statements and license texts required for the components distributed with that release. [Native runtime preparation](src/build/prepare-runtime.mjs) · [Viewer build](src/viewer/build.mjs)
