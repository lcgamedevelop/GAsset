# GAsset

GAsset manages game assets in local and remote workspaces. The Go/MyGo desktop supports split file panes, file operations, previews, diagrams, Git, and application settings. The same executable serves workspace tools over MCP in headless mode.

## Quick Start

Install Node.js 24 and the Go version pinned in `go.mod`. Run these commands from the repository root.

```sh
npm --prefix src/viewer ci
node src/build/package.mjs
```

Open the package under `build/go-port-packages/<target>/`. Pass `--headless` to serve MCP. [Build and run](docs/current/building.md)

## Documentation

- [Documentation index](docs/README.md)
- [Repository instructions](AGENTS.md)
- [Runtime and ownership](docs/current/architecture.md)
- [Development](docs/current/development.md) and [Testing and Acceptance](docs/current/testing.md)
