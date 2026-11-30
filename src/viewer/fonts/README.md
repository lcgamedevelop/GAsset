# Diagram font

`diagram-latin.woff` uses the Noto Sans SC Regular Sans2.004 font. The [upstream source](https://github.com/notofonts/noto-cjk/blob/Sans2.004/Sans/SubsetOTF/SC/NotoSansSC-Regular.otf) has SHA-512 `2ee83beb6658792c6b963010462515ff1187aafe64930c1a7465dc26e86ab5236dc98cb006986e5fcd60876bedef7f00e4e1cb86bbf590bba000a00187af0ee3`.

The Latin web subset retains characters present in `U+0000–052F`, `U+1E00–1EFF`, and `U+2000–22FF`. The CJK pack includes the supported ideographs, Japanese kana and CJK punctuation from the same SC font. Hangul syllables and jamo use [Noto Sans KR from Sans2.004](https://github.com/notofonts/noto-cjk/blob/Sans2.004/Sans/SubsetOTF/KR/NotoSansKR-Regular.otf), SHA-512 `71d8db8b6078a68078dabe434cb2aecdb761694f65fb91800a62743bf987ab866c6b63fe7db93c709643608a3879041252748b1035f00a0c21f3f2b1f7037f9d`. Uncovered characters use the platform fallback.

The subsets use fontTools 4.63.0 with Brotli 1.2.0 for WOFF2. Their family and PostScript names use GAsset Diagram and `GAssetDiagram-Regular`. The `GCJK1` pack stores each subset as a big-endian 16-bit code point bucket, a 32-bit byte count and that many bytes of WOFF2. Each bucket spans 512 code points. The build verifies `cjk-buckets.json` and emits one lazy font module per bucket. Diagrams load those modules before layout and embed only the modules their rendered labels use. The [SIL Open Font License](OFL.txt) accompanies the fonts in both desktop and browser-renderer bundles.

## UI Preview font

`preview-inter-regular.ttf` is the Inter body font bundled for artboards. Its SHA-256 is `5fa37a56d9c4f1f12279bc3fe772829290a08dc057306663b56a03bfa519dc1c`. The desktop loads it for artboard captions and includes the [Inter license](LICENSE-Inter.txt).
