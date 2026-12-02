# Dev and Main Release Workflow Live Acceptance

The current guides record the active workflow and completed branch setup. [Development workflow](../../current/documents/development.md#git-and-dependencies) · [Release guide](../../current/documents/releasing.md) · [Workflow component diagram](../../current/class-diagrams/dev-main-release-flow.mmd)

## Development Preview

Use the first authorized preview dispatch on `dev` to verify the selected source commit and all six package targets. Check the manifest, checksums, and retained files on the runner. [Preview workflow](../../../.github/workflows/release-development.yml)

## First Stable Promotion

Use the last published stable release as the version baseline. For the first authorized promotion from `dev` into `main`, verify the exact PR merge candidate before creating the merge commit. Check that the automatic stable run selects that merge commit, verifies the recorded test, retains intermediate files, and publishes all six packages under the matching tag. [Stable workflow](../../../.github/workflows/release-stable.yml)

Record the PR, CI run identifiers, and release evidence under ignored `build/`. Retire this plan after both live checks pass. [Release acceptance](../../current/documents/testing.md#release-acceptance)
