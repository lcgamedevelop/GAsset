# GAsset

English · [简体中文](README.zh-CN.md)

GAsset is a game asset manager for local and remote workspaces, built with Go, MyGo, and SQLite. The desktop and headless MCP server share the same workspace runtime.

- Browse, sort, and filter mounted folders in independent file panes. Review copy, move, and delete operations and recover supported changes.
- Preview assets, open class diagrams, mind maps, and UI previews, and return to the original file location.
- Browse Git and SVN projects in Version Control, inspect changes, and compare document and image versions.
- Connect to remote workspaces or serve a mounted workspace through MCP without a desktop window.

## Quick Start

GAsset releases support Windows, macOS, and Linux on x64 and ARM64. Get the matching host, runtime, assets, and plugin files for your target. Keep the Windows executable or macOS app beside the companion directories. On Linux, pass the download directory to `install.sh`. GAsset Dev can be installed alongside GAsset. [Release downloads](https://github.com/lcgamedevelop/GAsset/releases) · [Build targets](docs/current/documents/building.md#build-targets)

To build the Windows x64 package from source, install Node.js 26 and the Go version pinned in [go.mod](go.mod). On macOS and Linux, install `unzip` for the bundled media decoder. Run these commands from the repository root.

```sh
npm --prefix src/viewer ci
node src/build/package.mjs --target windows-amd64
```

Open `build/go-port-packages/windows-amd64/GAsset.exe` beside the generated `runtime/`, `assets/`, and `plugins/` directories. Choose `--target darwin-arm64` for Apple Silicon, `--target darwin-amd64` for Intel, or the Linux target for your architecture. [Build and run](docs/current/documents/building.md)

## Documentation

- [Workspaces and files](docs/current/documents/filesystem.md) · [Settings](docs/current/documents/settings.md) · [Keyboard shortcuts](docs/current/documents/keyboard-shortcuts.md)
- [Headless and remote MCP](docs/current/documents/mcp-host.md) · [Plugins and SDK](docs/current/documents/plugin-boundaries.md)
- [Architecture](docs/current/documents/architecture.md) · [Documentation index](docs/README.md)

## Contributing and License

Start a topic branch from `dev` and open a pull request into `dev`. The contribution and release guides cover pre-merge checks, on-demand previews, and stable releases from `main`. [Contributing](CONTRIBUTING.md) · [Versioning and releases](docs/current/documents/releasing.md) · [Security](SECURITY.md)

GAsset is licensed under MIT. Bundled components carry their own licenses. [License](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md)
