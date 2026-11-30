# Contributing to GAsset

Start from the current `main` on a topic branch and open a pull request. Describe the behavior or documentation change, link the affected entry points, and report the checks you ran. Maintainers exercise the reviewed changes before merging. [Architecture constraints](docs/current/architecture-constraints.md) · [Development guide](docs/current/development.md)

## Commit Messages

Give each commit one clear objective. Use multiple small commits when the work covers several objectives. Write a specific English subject and a body that lists the changes and verification. Preserve the individual commits when merging the pull request. [Commit and release rules](docs/current/releasing.md#commit-messages)

```text
fix: keep file selection after a tree refresh

Changes
- Restore the selected row when its mounted path survives the refresh.
- Clear the selection when the path is removed.

Validation
- Ran the native Files tree tests on Windows x64.
```

## Verification

Use Node.js 24 and the Go version pinned in [go.mod](go.mod). Build the viewer before Go tests. Run the relevant tests, the consolidated suite, and MyGo vet for application changes. Check local links, documented entry points, Mermaid sources, and affected artboards for documentation changes. [Build and run](docs/current/building.md) · [Testing and acceptance](docs/current/testing.md)

Update both language editions when changing the project README. Write other documents and diagram labels in English. Keep application UI translations in locale resources. Include the version update required for the merge in the same pull request. [Documentation index](docs/README.md) · [Version rules](docs/current/releasing.md#version-number)
