# Split Package Platform Acceptance

Windows x64 native acceptance and local cross-builds for six targets are recorded in the implemented contract. This plan tracks native and release-runner checks for the split downloads. [Issue #98](https://github.com/lcgamedevelop/GAsset/issues/98) · [Implemented contract](../../current/documents/independent-component-builds.md#verification)

| Path | Acceptance |
| --- | --- |
| Native desktop and headless | Assemble the matching split files on Windows ARM64, macOS x64 and ARM64, and Linux x64 and ARM64. Launch desktop and headless with isolated state. Verify SQLite, the terminal, a viewer export, and official package activation. |
| Native installation and update | Exercise the Linux installer with an open installation read and after it closes. Replace the macOS bundle and its companion files while closed. Confirm stable and preview profiles retain their catalogs and saved plugin enablement. Verify the missing runtime diagnostic on an ordinary desktop launch. |
| Release runner | Verify the current merge tree with the self-hosted Linux suite. Assemble the full six-target preview or stable receipt for the authorized revision. Verify each artifact and retry using the same receipt. Check the tag and complete GitHub asset inventory when publication is authorized. |

Record platform, architecture, source revision, channel, artifact digests, and the observed outcomes. Use the official [build guide](../../current/documents/building.md) and [release verification procedure](../../current/documents/releasing.md#build-and-publish).
