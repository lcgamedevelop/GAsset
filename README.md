# GAsset

English · [简体中文](README.zh-CN.md)

GAsset is a game asset manager for local and remote workspaces, built with Go, MyGo, and SQLite. The desktop and headless MCP server share the same workspace runtime.

- Browse, sort, and filter mounted folders in independent file panes. Review copy, move, and delete operations and recover supported changes.
- Preview assets, open class diagrams, mind maps, and UI previews, and return to the original file location.
- Browse Git projects, inspect changes, and compare indexed document and image versions.
- Connect to remote workspaces or serve a mounted workspace through MCP without a desktop window.

## Quick Start

GAsset releases support Windows and macOS. Run the standalone `GAsset.exe` on Windows or open `GAsset.app` on macOS, then add a workspace folder. Linux is available as a source build. [Release downloads](https://github.com/lcgamedevelop/GAsset/releases) · [Build targets](docs/current/building.md#build-targets)

To build the Windows x64 package from source, install Node.js 24 and the Go version pinned in [go.mod](go.mod). Run these commands from the repository root.

```sh
npm --prefix src/viewer ci
node src/build/package.mjs --target windows-amd64
```

Open `build/go-port-packages/windows-amd64/GAsset.exe`. On a macOS build host, choose `--target darwin-arm64` for Apple Silicon or `--target darwin-amd64` for Intel. The build guide also covers Linux source builds and headless setup. [Build and run](docs/current/building.md)

## Documentation

- [Workspaces and files](docs/current/filesystem.md) · [Settings](docs/current/settings.md) · [Keyboard shortcuts](docs/current/keyboard-shortcuts.md)
- [Headless and remote MCP](docs/current/mcp-host.md) · [Plugins and SDK](docs/current/plugin-boundaries.md)
- [Architecture](docs/current/architecture.md) · [Documentation index](docs/README.md)

## Contributing and License

Use a topic branch and open a pull request against `main`. The contribution and release guides cover checks, commit messages, and version updates. [Contributing](CONTRIBUTING.md) · [Versioning and releases](docs/current/releasing.md) · [Security](SECURITY.md)

GAsset is licensed under MIT. Bundled components carry their own licenses. [License](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md)
