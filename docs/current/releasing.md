# Versioning and Releases

## Version Number

GAsset starts at `0.0.1` and uses the three numeric components `MAJOR.MINOR.PATCH`. The `version` field in [mygo.json](../../mygo.json) is the source of the package version. Public API changes refer to the documented MCP tool contracts and the provider SDK protocol. [Semantic Versioning 2.0.0](https://semver.org/) · [MCP](mcp-host.md) · [Provider SDK](plugin-boundaries.md)

| Change to `main` | Version update | Example |
| --- | --- | --- |
| Compatible fixes | Increment PATCH | `0.0.1` to `0.0.2` |
| Compatible features or public API deprecations | Increment MINOR and reset PATCH | `1.2.3` to `1.3.0` |
| Incompatible public API change after `1.0.0` | Increment MAJOR and reset MINOR and PATCH | `1.2.3` to `2.0.0` |

During `0.y.z` development, record API changes in the commit body and use a MINOR increment for deliberate incompatible changes. The team selects `1.0.0` when the public API is ready to stabilize.

Advance the version once for every merge. Include the version update in the pull request and use the highest applicable change level. Refresh it against the current `main` if another pull request merges first. Use PATCH for documentation and maintenance changes that leave the public API and features unchanged. A formal release uses the version already recorded in the selected main commit.

## Commit Messages

Each commit serves one clear objective. Use separate commits for separate objectives, even within a single pull request. Write an English subject that names the change and a body with a **Changes** list and a **Validation** list. Include meaningful removals and migration effects when applicable. Record the reason for deferred verification. Preserve the individual commits on `main`. [Commit example](../../CONTRIBUTING.md#commit-messages)

## Build and Publish

| Actions entry | Source revision | GitHub publication | Application |
| --- | --- | --- | --- |
| [GAsset Stable Release](../../.github/workflows/release-stable.yml) | Selected `main` commit or an explicit full SHA reachable from it | Release tagged `v<version>`. The newest stable version is marked Latest. | GAsset |
| [GAsset Development Release](../../.github/workflows/release-development.yml) | Commit at the selected dispatch ref | Pre-release tagged `dev-v<version>-dev.<run number>` | GAsset Dev |

Each entry independently builds the six Windows, macOS, and Linux targets on the team's Linux self-hosted runner. Each run repeats the pull request checks on the selected source revision, verifies the platform and source recorded by every executable, and writes the downloads with SHA-256 checksums, release notes, and licensing information to disk. A build-only dispatch on a topic branch can use either entry to validate its packaging. [Pull request validation](testing.md#pull-request-validation) · [Shared workflow](../../.github/workflows/go-ci.yml) · [Build targets](building.md#build-targets) · [Third-party notices](../../THIRD_PARTY_NOTICES.md)

The self-hosted runner retains packages at `$RUNNER_TOOL_CACHE/gasset-ci/releases/<channel>/<run-id>-<attempt>` and caches under `$RUNNER_TOOL_CACHE/gasset-ci/cache`. The run summary reports the package path. Build-only runs keep their packages on the runner. The workflow uses runner storage for package handoff and caching.

Select `publish` to have the same runner read its verified packages directly from disk. The publish step checks the checksum list and the candidate revision again, uploads the full set to a GitHub Release draft, and verifies the uploaded assets before making the Release or Pre-release visible. It verifies any existing tag against the selected commit. A failed upload leaves a draft eligible for retry with the same revision. Published releases retain their original assets and tag.

The publish step uses the repository's `GASSET_RELEASE_TOKEN` secret when configured and otherwise uses the built-in Actions token. GitHub requires a repository-scoped token with Contents and Workflows write access when the selected candidate has different workflow files from the default branch. Build-only dispatches need no release token. [GitHub release permissions](https://docs.github.com/en/rest/releases/releases#create-a-release)

For the initial `v0.0.1` draft, enter its original full main SHA as `revision` and leave `previous_release` empty. The workflow uses its own checkout for the release tooling and the selected historical checkout for tests and application binaries. Signed updates are optional. Unsigned downloads support manual installation.

## Release Notes

Use every commit on the first-parent history of `main` after the previous published tag through the new tag, in chronological order. Include each subject, body, and SHA. For the first release, start at the root commit. Use the last published tag as the base, since intermediate merges also advance the package version.

On the stable entry, enter the last published stable tag as `previous_release`. Leave it empty for the first release. The development entry uses the selected commit's notes by default. The release directory includes `release-notes.md`, which becomes the Release body. Signed update manifests carry the same entries.

To generate the file locally, use the previous published tag and the revision to release. The upper end can be the candidate commit before it receives its tag.

```sh
mkdir -p build
git log --reverse --first-parent --format='### %s%n%nCommit `%H`%n%n%b' \
  v0.0.1..v0.0.2 > build/release-notes.md
```

For the first release, pass only the candidate revision as the revision argument. Verify that the notes cover the complete commit range and use the resulting file as the GitHub Release body. Record the release in the [changelog](../../CHANGELOG.md).

## Signed Desktop Updates

| Channel | GitHub Actions public-key variable | GitHub Actions private-key secret |
| --- | --- | --- |
| Stable | `GASSET_UPDATE_PUBLIC_KEY` | `MYGO_UPDATER_PRIVATE_KEY` |
| Development | `GASSET_DEV_UPDATE_PUBLIC_KEY` | `MYGO_DEV_UPDATER_PRIVATE_KEY` |

Use a MyGo key pair per channel and keep it consistent across that channel's signed releases. Enable `signed_updates` to build all six update manifests, their signed archives, and any deltas. The updater needs access to public feed assets. A private repository supports manual downloads by authorized users. An unsigned release at the head of a channel provides manual downloads until a newer signed release supplies update manifests. [MyGo signing keys](https://github.com/egoist/mygo/blob/v0.10.0/docs/updates.md#set-up) · [Desktop updates](desktop-updates.md) · [Local package command](building.md#signed-desktop-packages)
