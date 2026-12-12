# Changelog

## 0.2.0

- Use one Version Control panel for Git and SVN. Browse Git branches and commit graphs, switch between list and folder tree views, and stage changes or draft commits in place.
- Register built-in and external plugins through provider SDK 2. Disable plugins that fail during startup and show their failures in one report. External packages need a worker for the installation target.
- Generate resource thumbnails on demand and improve Git status, image comparison, and artboard preview responsiveness.
- Preserve image slicing and layout data in artboard exports, and keep Preview titles clear when zooming.
- Distribute desktop hosts, runtimes, assets, and plugin ZIPs separately for the six supported targets. Install the matching runtime and asset downloads beside the host.

## 0.1.1

Keep the current folder breadcrumb visible in the minimum-width Files toolbar at Linux text metrics.

Run the full self-hosted suite before merges and store build packages and caches on the runner. [Release rules](docs/current/documents/releasing.md)

## 0.1.0

Add independent stable and development releases for Windows, macOS, and Linux. Install GAsset and GAsset Dev side by side with separate profiles and update feeds. [Release rules](docs/current/documents/releasing.md)

## 0.0.1

Initial source baseline for GAsset. It includes the Go/MyGo desktop, SQLite workspace catalogs, local and remote file browsing, in-app document views, Git, and headless MCP. [Project overview](README.md) · [Version and release rules](docs/current/documents/releasing.md)
