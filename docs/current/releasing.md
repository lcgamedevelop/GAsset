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

The team runs CI on its self-hosted runners. After each merge, a team member dispatches the workflow for the accepted main revision. The workflow verifies it and uploads the packages as Actions artifacts. For a formal release, enable signed updates and tag the verified main commit `v<version>`. Attach its packages, update files, SHA-256 checksums, and license notices to the GitHub Release. Publish later changes with a new version, tag, and release. [CI workflow](../../.github/workflows/go-ci.yml) · [Build targets](building.md) · [Third-party notices](../../THIRD_PARTY_NOTICES.md)

Official releases cover Windows and macOS. Build macOS packages on a macOS runner and verify packages on their target platforms. Linux users build from source using the Linux targets in the build guide. [Platform and target matrix](building.md#build-targets)

## Release Notes

Use every commit on the first-parent history of `main` after the previous published tag through the new tag, in chronological order. Include each subject, body, and SHA. For the first release, start at the root commit. Use the last published tag as the base, since intermediate merges also advance the package version.

The signed workflow builds the notes for the selected revision. Enter the last published tag as `previous_release`. Leave it empty for the first release. The Actions archive includes the generated `release-notes.md` and the update manifests carry the same entries.

To generate the file locally, use the previous published tag and the revision to release. The upper end can be the candidate commit before it receives its tag.

```sh
mkdir -p build
git log --reverse --first-parent --format='### %s%n%nCommit `%H`%n%n%b' \
  v0.0.1..v0.0.2 > build/release-notes.md
```

For the first release, pass only the candidate revision as the revision argument. Verify that the notes cover the complete commit range and use the resulting file as the GitHub Release body. Record the release in the [changelog](../../CHANGELOG.md).

## Signed Desktop Updates

Create a stable MyGo signing key pair for the project and store the private key in the team's secret store. Configure `GASSET_UPDATE_PUBLIC_KEY` as a GitHub Actions variable and `MYGO_UPDATER_PRIVATE_KEY` as an Actions secret. Keep the same key pair across releases so installed applications can verify later packages. [MyGo signing keys](https://github.com/egoist/mygo/blob/v0.10.0/docs/updates.md#set-up)

Dispatch the self-hosted workflow on the release candidate with `signed_updates` enabled and select the required platforms. A macOS runner can build all four targets. For each published target, attach `update-<target>.json`, its signed archive, and any deltas listed in the manifest with their original names. Use `release-notes.md` from the same run. Mark the matching `v<version>` release as the latest stable release after uploading all files. The update feed needs public access to those assets. Windows installations use the executable name `GAsset.exe`. Preserve it inside any platform-labeled download archive. [Desktop updates](desktop-updates.md) · [Local package command](building.md#signed-desktop-packages)

Generate `SHA256SUMS` after assembling the final release downloads. Hash the exact files to upload and use their published filenames in the checksum file.
