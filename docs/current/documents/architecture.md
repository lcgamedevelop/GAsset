# Architecture and Ownership

## Go Desktop and Headless

The entry point selects the desktop, headless MCP, MCP CLI, or an isolated provider. Desktop and headless open the same host runtime, which owns the application state directory. Independent hosts can run with distinct state directories. A host owns workspace registrations, active sessions, file operations, provider packages, thumbnail policy, and the renderer. [Entry point](../../../src/main.go) · [Runtime](../../../src/framework/host/runtime.go) · [Runtime diagram](../class-diagrams/go-runtime.mmd)

The desktop creates one MyGo window. Views own pane navigation, selection, settings, and document presentation. Background work publishes to the window through `Window.Update`. Pane and viewer identities include the active workspace. Desktop and headless can keep multiple workspace sessions open. The headless listener serves a host scope before a workspace opens. [Desktop](../../../src/app/desktop/desktop.go) · [Headless](../../../src/app/headless/headless.go)

## Workspaces and Files

A session opens a SQLite catalog and watches its registered mounts. The catalog stores indexed entries, associations, and processing policy in application state. The workspace registration persists the active roots and presentation. File mutations resolve a mounted path and the exact source revision, stage the result, and publish to an unoccupied destination. The shared file service records recovery and undo receipts. [Files and recovery](filesystem.md) · [Workspace services](systems.md#workspaces-and-sessions)

## Providers and Rendering

The plugin host validates packages and binds contributions to installed generations. Git and external packages use separately installed executables under the MCP stdio contract. The other built-in workers use GAsset provider mode. Host-owned operations resolve permissions, index reads, viewer actions, and file publication before delegating provider work. [Provider SDK](../../../src/sdk/protocol.go) · [Plugin boundaries](plugin-boundaries.md)

MyGo presents graphic documents in the system WebView using bundled resources. Go owns the page scope, source revisions, and export paths. The thumbnail service applies content and cache policy, starts local browser rendering for graphic documents, and uses Go decoding for raster images. [UI bindings](ui-bindings.md) · [Thumbnail service](../../../src/framework/thumbnails/service.go)

## Automation and Shutdown

Desktop automation publishes a scoped local grant. Version Control uses the local or selected remote MCP endpoint. The standalone MCP command accepts an explicit endpoint and workspace. The headless host serves application and workspace scopes over Streamable HTTP. For non-loopback access, configure TLS or explicitly allow cleartext HTTP with `--allow-http`. Provider workers use bounded stdio locally. Read, write, and administration permissions control tool registration. [Headless setup](building.md#headless-mcp) · [Host and Git runtime](mcp-host.md)

Shutdown stops admission and cancels outstanding work before closing sessions, providers, and rendering. Workspace close drains its scope while retaining its registration and data. [Shutdown](../../../src/framework/host/runtime.go) · [Window close](window-close.md)
