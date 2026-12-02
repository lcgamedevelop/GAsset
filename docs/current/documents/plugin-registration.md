# Framework, Core, and Plugin Registration

GAsset ships Files, Version Control, document, image, media, Unity, and DCC features as built-in packages. Desktop and headless use the same SDK 2 registry, workspace scopes, and startup recovery. The shipped packages retain their package IDs and existing workspace data. [Requirement #95](https://github.com/lcgamedevelop/GAsset/issues/95) · [Package and startup contract](plugin-boundaries.md)

## Design Sources

- [Workspace, plugin management, and startup artboards](../design/plugin-registration.uipreview)
- [Registration and recovery feature map](../mindmaps/plugin-registration.mmd)
- [Runtime and package registration](../class-diagrams/plugin-registration-runtime.mmd)
- [Scoped command, event, and render dispatch](../class-diagrams/plugin-registration-dispatch.mmd)

## Local Acceptance

The application source for both packages comes from the plugin registration topic. The package version is `0.1.1`. The build and verification receipts are kept under ignored `build/`.

| Target | Package | Checked behavior |
| --- | --- | --- |
| macOS ARM64 | `build/go-port-packages/darwin-arm64/GAsset.app` | Hidden desktop and headless startup with isolated state. Both package origins fail in one launch, remain installed, and stay disabled after restart. Explicit and interrupted safe-mode launches retain unrelated enablement and serve core mounted-folder queries. A failed registry write pauses the affected package and a subsequent launch commits the recorded disablement. |
| macOS ARM64 | Same package | Install, replace, disable, enable, and uninstall an SDK 2 external ZIP. Reject a mismatched SDK and a failed replacement candidate. Verify scoped commands and catalog notifications. Render the external PNG and a Production Media audio thumbnail with the bundled decoder. |
| Windows x64 | `build/go-port-packages/windows-amd64/GAsset.exe` | Cross-package the executable and its target provider ZIPs. Native Windows desktop acceptance remains pending. |

The native UI tester exercises the startup dialog, its management action, and the core workspace overview. The Go tests cover the shared registry, checked file and document operations, and Git and SVN history and commits. [Verification](testing.md) · [Build targets](building.md#build-targets)
