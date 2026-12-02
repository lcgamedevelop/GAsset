# Testing and Acceptance

## Go Desktop and Headless

Use the pinned toolchain from the repository root.

```sh
npm --prefix src/viewer ci
npm --prefix src/viewer run build
CGO_ENABLED=0 go test -p 2 -count=1 ./...
CGO_ENABLED=0 go tool mygo vet .
node src/build/package.mjs --target windows-amd64
```

Use `ui.NewTester` for control layout, keyboard actions, and frame lifecycle. For a changed desktop workflow, open the packaged app with isolated state and verify the native entry, result, and recovery behavior. Check English, Simplified Chinese, relevant font sizes, and affected window widths.

For headless changes, open a temporary mounted workspace through the packaged entry point. Use actual MCP tools to exercise granted reads and writes, expected receipts, restart, and close. Validate transfer interruption, admission, retry, and provider generation changes when related to the change. [Headless setup](building.md#headless-mcp) · [File operations](filesystem.md#file-changes-and-recovery)

The SVN workspace fixture uses `svn`, `svnadmin`, and `svnlook` with two isolated working copies. Set `GASSET_REQUIRE_SVN=1` so a missing executable fails the run. The shared Linux test action installs Subversion and sets this variable. [SVN MCP acceptance](../../../src/app/headless/mcp_svn_test.go)

For documentation changes, check links, Mermaid and artboard sources, and the matching product entry points. Record observed platform, build, fixture, and raw output under ignored `build/`. Report native display and input checks separately from cross-built packages. Trigger CI explicitly when authorized.

## Pull Request Validation

Documentation-only pull requests change only files under `docs/` and Markdown files elsewhere in the repository. GitHub's path filters skip the pull request test workflow and the automatic stable release event for these changes. Run the local documentation checks and report the results in the PR. [Pull request workflow](../../../.github/workflows/go-pr.yml) · [Automatic release workflow](../../../.github/workflows/release-stable.yml) · [GitHub path filters](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#onpushpull_requestpull_request_targetpathspaths-ignore)

**GAsset Pull Request Tests** runs on the team's Linux self-hosted runner when a repository PR into `dev` or `main` includes a path outside those filters. It builds the viewer, tests the release contract, runs the consolidated Go suite and MyGo vet, and verifies the tested merge against the PR head and base. The consolidated suite uses two concurrent test packages to bound the combined load of isolated plugin and browser fixtures. Stable promotions and hotfixes include a version increase in `mygo.json`. The workflow verifies that increase and records the tested tree and run identity for `dev` promotions. [Shared test action](../../../.github/actions/test-desktop/action.yml)

Before merging a PR that triggers CI, match the current head and base to the commits listed in the successful **Linux full suite** run summary. If the base moved, rebase the topic or close and reopen the unmerged PR to start a new check. Synchronizing `main` into `dev` after a hotfix also starts a new check on an open promotion. A rerun uses the original event's revision. The automatic stable job compares the actual two-parent merge tree with a successful test attempt before packaging. [Workflow component diagram](../class-diagrams/dev-main-release-flow.mmd) · [GitHub workflow reruns](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)

## Release Acceptance

- Run `node --test src/build/release.test.mjs src/build/release-flow.test.mjs` to verify the channels, target and asset sets, merge evidence, version gate, and complete release note range.
- Dispatch the preview on `dev` or the manual stable entry on `main` with `publish` cleared. Verify the six targets in the runner-local directory, the selected revision in `release.json`, matching checksums, and a runnable installation on each target platform.
- For an authorized release, verify the stable Release or development Pre-release with six complete downloads. Check that the stable tag points to the exact merged revision and that a retry uses the same revision. For signed channels, verify feed isolation and update each app with both installed. [Release workflows](releasing.md#build-and-publish) · [Desktop update acceptance](desktop-updates.md#acceptance)
