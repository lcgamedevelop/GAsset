# Testing and Acceptance

## Go Desktop and Headless

Use the pinned toolchain from the repository root.

```sh
npm --prefix src/viewer ci
npm --prefix src/viewer run build
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go tool mygo vet .
node src/build/package.mjs --target windows-amd64
```

Use `ui.NewTester` for control layout, keyboard actions, and frame lifecycle. For a changed desktop workflow, open the packaged app with isolated state and verify the native entry, result, and recovery behavior. Check English, Simplified Chinese, relevant font sizes, and affected window widths.

For headless changes, open a temporary mounted workspace through the packaged entry point. Use actual MCP tools to exercise granted reads and writes, expected receipts, restart, and close. Validate transfer interruption, admission, retry, and provider generation changes when related to the change. [Headless setup](building.md#headless-mcp) · [File operations](filesystem.md#file-changes-and-recovery)

For documentation changes, check links, Mermaid and artboard sources, and the matching product entry points. Record observed platform, build, fixture, and raw output under ignored `build/`. Report native display and input checks separately from cross-built packages. Trigger CI explicitly when authorized.
