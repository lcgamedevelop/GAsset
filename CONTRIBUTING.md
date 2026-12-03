# Contributing to GAsset

Start a topic branch from the fetched `dev` in your primary checkout and open a pull request into `dev`. Use the affected component's local build when iterating. Describe the change, link the affected entry points, and report the checks you ran. Documentation-only pull requests use local checks. For other pull requests, maintainers verify the self-hosted **Linux full suite** for the current merge candidate before merging. [Local builds](docs/current/documents/building.md#local-component-builds) · [Architecture constraints](docs/current/documents/architecture-constraints.md) · [Pull request validation](docs/current/documents/testing.md#pull-request-validation)

Finish a merged short-lived topic by verifying and deleting its local and remote branches. [Post-merge branch cleanup](docs/current/documents/development.md#post-merge-branch-cleanup)

## Commit Messages

Give each commit one clear objective. Use multiple small commits when the work covers several objectives. Write a specific English subject and a body that lists the changes and verification. Preserve the individual commits when merging the pull request. [Commit and release rules](docs/current/documents/releasing.md#commit-messages)

```text
fix: keep file selection after a tree refresh

Changes
- Restore the selected row when its mounted path survives the refresh.
- Clear the selection when the path is removed.

Validation
- Ran the native Files tree tests on Windows x64.
```

## Verification

Use Node.js 24 and the Go version pinned in [go.mod](go.mod). Build the viewer before Go tests. Run the relevant tests, the consolidated suite, and MyGo vet for application changes. Check local links, documented entry points, Mermaid sources, and affected artboards for documentation changes. [Build and run](docs/current/documents/building.md) · [Testing and acceptance](docs/current/documents/testing.md)

Update both language editions when changing the project README. Write other documents and diagram labels in English. Keep application UI translations in locale resources. Prepare the stable version and changelog for a `dev` promotion or production hotfix. [Documentation index](docs/README.md) · [Version rules](docs/current/documents/releasing.md#version-number)
