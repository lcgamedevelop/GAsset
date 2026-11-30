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

## Pull Request Validation

**GAsset Pull Request Tests** runs on the team's Linux self-hosted runner for pull requests into `main` from repository branches. It checks the prospective merge, builds the viewer, tests the release contract, runs the consolidated Go suite, and runs MyGo vet. Update the PR and wait for the latest **Linux full suite** result after a failure or source change. Both release entries rerun the same checks before building the selected release revision. [Pull request workflow](../../.github/workflows/go-pr.yml) · [Shared test action](../../.github/actions/test-desktop/action.yml)

## Release Acceptance

- Run `node --test src/build/release.test.mjs` to verify channel identity, target selection, manifest routing, and artifact checksums.
- Dispatch each release entry with `publish` cleared. Verify the six targets in the runner-local directory reported in the run summary, the selected revision in `release.json`, matching checksums, and a runnable installation on each target platform.
- Enable publication after acceptance. Verify the stable Release and development Pre-release with six complete packages each. For signed channels, verify feed isolation and repeat an update with both desktop applications installed. [Release workflows](releasing.md#build-and-publish) · [Desktop update acceptance](desktop-updates.md#acceptance)
