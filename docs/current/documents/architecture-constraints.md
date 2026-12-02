# Architecture Constraints

These rules apply to the Go desktop and headless host. Review changes against the [runtime](architecture.md) and the [acceptance guide](testing.md).

## ARCH-01 Go Composition and MyGo Controls

Compose the application in `src/app/` and shared services in `src/framework/`. Put provider behavior in `src/plugins/` and public package and command types in `src/sdk/`. Use MyGo controls for native UI and the bundled WebView application for graphic documents.

## ARCH-02 Reuse and Dependency Direction

Application and providers use shared services through their owning packages. Keep framework code independent of application views. Provider packages use the `src/sdk` contract. Justify shared additions with reused behavior or a missing primitive. Keep public interfaces scoped to callers.

## ARCH-03 Platform Backends and Build Selection

Select native differences with Go platform files and build tags. Reuse shared algorithms. Build with `CGO_ENABLED=0`, the pinned MyGo CLI, and the supported runtime assets. Report platform verification separately from cross-builds. [Build targets](building.md#go-desktop-and-headless)

## ARCH-04 File Semantics and Physical I/O

Resolve mounted paths and current source revisions before admission. Preserve an occupied target and stage results before publication. Return one outcome for each admitted action. Use checked file identities, scoped handles, and journal records for retries and undo. [File operations](filesystem.md#file-changes-and-recovery)

## ARCH-05 Storage, Cache, and Data Paths

Use versioned JSON for preferences and workspace registrations and SQLite for indexed data. Keep one host owner per state directory. Store derived cache separately from source assets and retained recovery objects. Use the owning service to clear or rebuild derived artifacts.

## ARCH-06 Tasks, Budgets, and Delivery

Run potentially blocking operations off the UI thread. Apply cancellation and existing byte and work limits throughout a job. Scope results to the requesting workspace and provider generation. Publish UI updates through its window. [Services](systems.md) · [UI state](ui-bindings.md#bindings)

## ARCH-07 Instance Lifecycle

A session owns activity for its selected roots. On close, remove admission, cancel work, and drain the scope before releasing storage and providers. Provider disablement withdraws contributions and retires worker generations. Make repairs through the current package registry. [Plugin lifecycle](plugin-boundaries.md#lifecycle)

## ARCH-08 Schema Sources, Interfaces, and Acceptance

Keep Go types and manifests as the source of schemas and publish one active contract for each operation. Update callers, docs, and the feature map when behavior changes. Build and validate through the normal desktop or headless entry point.

## ARCH-09 MCP Coverage for Business Commands

Use discoverable tools with typed parameters and scoped permissions. Share domain operations between local UI and remote callers when both expose the action. Add tests for changed grants, file results, provider lifecycle, and error outcomes. [MCP](systems.md#mcp)
