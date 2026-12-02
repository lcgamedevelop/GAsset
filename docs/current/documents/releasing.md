# Versioning and Releases

## Version Number

GAsset starts at `0.0.1` and uses the three numeric components `MAJOR.MINOR.PATCH`. The `version` field in [mygo.json](../../../mygo.json) is the source of the package version. Public API changes refer to the documented MCP tool contracts and the provider SDK protocol. [Semantic Versioning 2.0.0](https://semver.org/) · [MCP](mcp-host.md) · [Provider SDK](plugin-boundaries.md)

| Changes in the stable promotion or hotfix | Version update | Example |
| --- | --- | --- |
| Compatible fixes | Increment PATCH | `0.0.1` to `0.0.2` |
| Compatible features or public API deprecations | Increment MINOR and reset PATCH | `1.2.3` to `1.3.0` |
| Incompatible public API change after `1.0.0` | Increment MAJOR and reset MINOR and PATCH | `1.2.3` to `2.0.0` |

During `0.y.z` development, record API changes in the commit body and use a MINOR increment for deliberate incompatible changes. The team selects `1.0.0` when the public API is ready to stabilize.

Advance `mygo.json` and update `CHANGELOG.md` while preparing a stable promotion or hotfix. Use the highest applicable change level since the previous published stable release. The new version must exceed the current `main` version and have an unused stable tag. Ordinary topic merges into `dev` keep the base version. Preview tags add the workflow run number to that base, for example `dev-v0.1.2-dev.17`. A formal tag uses the version in the selected `main` commit.

## Commit Messages

Each commit serves one clear objective. Use separate commits for separate objectives, even within a single pull request. Write an English subject that names the change and a body with a **Changes** list and a **Validation** list. Include meaningful removals and migration effects when applicable. Record the reason for deferred verification. Preserve the individual commits on `main`. [Commit example](../../../CONTRIBUTING.md#commit-messages)

## Build and Publish

| Team action | Trigger and selected revision | Publication |
| --- | --- | --- |
| Open or update a topic PR into `dev` | Documentation-only topics use local checks. **Linux full suite** checks the prospective merge for other topics. Use **Rebase and merge** after verification. | Source integration and [post-merge branch cleanup](development.md#post-merge-branch-cleanup). |
| Request a preview | Dispatch [GAsset Development Release](../../../.github/workflows/release-development.yml) on `dev`. It uses the selected `dev` commit. | GAsset Dev packages on the runner. Select `publish` for a `dev-v<version>-dev.<run number>` Pre-release. |
| Promote `dev` into `main` | Review the whole `dev` snapshot and wait for **Linux full suite**. Use **Create a merge commit**. [GAsset Stable Release](../../../.github/workflows/release-stable.yml) selects this PR's actual merge SHA. | Automatically publish the verified GAsset packages as `v<version>`. The newest stable version is marked Latest. |
| Retry or publish a production hotfix | Dispatch **GAsset Stable Release** on `main`. Select the verified full SHA for a retry. | Select `publish` to complete the stable release. |

```mermaid
flowchart LR
    dev[dev] --> topic[Topic branch]
    topic -->|Documentation only| docCheck[Local documentation checks]
    topic -->|Other changes| topicCheck[Linux full suite]
    docCheck -->|Rebase and merge| dev
    topicCheck -->|Rebase and merge| dev
    dev -->|Manual dispatch| preview[GAsset Dev preview]
    dev -->|Stable promotion PR| stableCheck[Linux full suite]
    stableCheck -->|Create a merge commit| main[main]
    main --> verified[Verify merged tree and test run]
    verified --> stable[GAsset stable release]
```

The automatic stable job accepts a merged `dev` PR from this repository into `main`. It compares the actual merge tree with the runner-local records for the PR's head and base and requires a successful Actions attempt for that tree. A rerun preserves earlier test records. The stable queue runs one publication at a time and retains pending promotions. Both entries repeat the source checks, build all six targets on the Linux self-hosted runner, and verify the platform and source revision in each executable. [Pull request validation](testing.md#pull-request-validation) · [Workflow component diagram](../class-diagrams/dev-main-release-flow.mmd) · [Shared workflow](../../../.github/workflows/go-ci.yml) · [Build targets](building.md#build-targets)

The self-hosted runner retains packages at `$RUNNER_TOOL_CACHE/gasset-ci/releases/<channel>/<run-id>-<attempt>` and caches under `$RUNNER_TOOL_CACHE/gasset-ci/cache`. The run summary reports the package path. A retry of the same run can reuse an earlier attempt's verified files. Build-only runs keep their downloads, notes, licensing information, and SHA-256 checksums on the runner. [Third-party notices](../../../THIRD_PARTY_NOTICES.md)

Publication reads the verified files directly from runner disk. It checks the checksum list and candidate revision, uploads the complete set to a draft, and verifies the uploaded assets before publishing. Rerun the original job to resume a failed publication. If dispatching a recovery manually, select the same SHA and signing settings as the original run. A completed release for the same tag and revision reports its existing URL. A tag pointing to another revision fails validation.

The publish step uses the repository's `GASSET_RELEASE_TOKEN` secret when configured and otherwise uses the built-in Actions token. GitHub requires a repository-scoped token with Contents and Workflows write access when the selected candidate has different workflow files from the default branch. Build-only dispatches need no release token. [GitHub release permissions](https://docs.github.com/en/rest/releases/releases#create-a-release)

A manual dispatch can select a full historical SHA reachable from `main`. The workflow uses the selected source checkout for its tests and binaries. For a production hotfix, prepare a new version on a `hotfix/` branch from `main`, merge after the PR check, dispatch the formal release, and synchronize `main` back to `dev`. [Development workflow](development.md#git-and-dependencies)

## Release Notes

Stable notes cover the full commit range from the highest earlier published stable tag reachable from the selected revision. This includes individual topic commits introduced through the promotion's second parent. Each entry carries the subject, body, and SHA. The first release starts at the root.

The stable job selects the earlier published tag automatically. A manual dispatch can override it with a published stable ancestor through `previous_release`. Development previews use the selected commit's notes. The release directory includes `release-notes.md`, which becomes the Release body. Signed update manifests carry the same entries.

To generate the file locally, use the previous published tag and the revision to release. The upper end can be the candidate commit before it receives its tag.

```sh
mkdir -p build
git log --reverse --topo-order --format='### %s%n%nCommit `%H`%n%n%b' \
  v0.1.1..v0.1.2 > build/release-notes.md
```

For the first release, pass only the candidate revision as the revision argument. Verify that the notes cover the complete commit range and use the resulting file as the GitHub Release body. Record the release in the [changelog](../../../CHANGELOG.md).

## Signed Desktop Updates

| Channel | GitHub Actions public-key variable | GitHub Actions private-key secret |
| --- | --- | --- |
| Stable | `GASSET_UPDATE_PUBLIC_KEY` | `MYGO_UPDATER_PRIVATE_KEY` |
| Development | `GASSET_DEV_UPDATE_PUBLIC_KEY` | `MYGO_DEV_UPDATER_PRIVATE_KEY` |

Use a MyGo key pair per channel and keep it consistent across that channel's signed releases. Enable `signed_updates` for a manual run. Set the repository variable `GASSET_STABLE_SIGNED_UPDATES` to `true` to sign automatic stable publications. Each signed run produces six update manifests, their signed archives, and any deltas. The updater needs access to public feed assets. A private repository supports manual downloads by authorized users. An unsigned release at the head of a channel provides manual downloads until a newer signed release supplies update manifests. [MyGo signing keys](https://github.com/egoist/mygo/blob/v0.10.0/docs/updates.md#set-up) · [Desktop updates](desktop-updates.md) · [Local package command](building.md#signed-desktop-packages)
