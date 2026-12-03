# AGENTS.md

Applies throughout the repository. GAsset uses Go and MyGo for the desktop and headless application. Write source, comments, logs, internal errors, repository documentation, and diagram labels in English. Maintain the project overview in English in `README.md` and in Simplified Chinese in `README.zh-CN.md`. Put application translations in separate locale resources.

## Collaboration and Delivery

- Perform local repository work in the primary checkout. Fetch the target branch and create or switch topic branches in that checkout. Do not create separate Git worktrees.
- Check source, branch, and working tree before editing. Protect existing changes and follow the [architecture constraints](docs/current/documents/architecture-constraints.md).
- Use the [planning skill](.agents/skills/gasset-plan/SKILL.md) for new features and interaction or architecture changes. Align the mind map and applicable UI artboards before drafting or updating class diagrams. Review and confirm the design before handing off the same requirement to the [implementation skill](.agents/skills/gasset-implement/SKILL.md). [Requirement delivery workflow](docs/current/documents/development.md#requirement-delivery)
- Follow [Development and Maintenance](docs/current/documents/development.md) for dependencies, Git, and documentation. Commits, pushes, merges, and remote history rewrites require explicit authorization.
- Maintain the [feature map](docs/current/mindmaps/overview.mmd) and [documentation index](docs/README.md). File Markdown, mind maps, class diagrams, and UI artboards in their respective subdirectories under `docs/plans/` or `docs/current/`. After acceptance, move the implemented artifacts to their official locations, repair links, and remove superseded plan entries. Keep pending scope in plans and raw evidence in ignored `build/`. [Documentation layout](docs/current/documents/development.md#documentation-layout-and-migration)

## Versioning and Commits

- Start ordinary topic branches from `dev` and open pull requests into `dev`. Validate documentation-only pull requests locally. Run the self-hosted **Linux full suite** on the current merge candidate for other pull requests. Rebase and merge topics, and use a merge commit for a verified `dev` promotion into `main`. Use the setup or hotfix procedure when it applies. [Development workflow](docs/current/documents/development.md#git-and-dependencies)
- After a short-lived topic merges, verify and delete its local and remote branches, then confirm both are absent. Keep `dev` and `main`. [Post-merge branch cleanup](docs/current/documents/development.md#post-merge-branch-cleanup)
- Use three-component SemVer versions in `mygo.json`, starting at `0.0.1`. Advance the version for a stable promotion or hotfix. Tag the formal release with the version of its verified main commit. Development previews add an independent run number.
- Give every commit one clear objective, a specific English subject, and a body with a **Changes** list and **Validation**. Use small, frequent commits when work has multiple objectives. Preserve these commits when merging and include each newly released commit since the previous published stable version in the release notes. [Versioning and releases](docs/current/documents/releasing.md)
- Run CI on the team's self-hosted runners. Team members control builder dispatch and release publication. Stable and development releases each target Windows, macOS, and Linux on x64 and ARM64.

## Code and Ownership

- Format Go with `gofmt`. Keep entry selection in `src/main.go`, application composition in `src/app/`, shared services in `src/framework/`, providers in `src/plugins/`, public provider contracts in `src/sdk/`, bundled web rendering in `src/viewer/`, and packaging in `src/build/`.
- Reuse the owning module's public interfaces and the pinned MyGo controls, shell, file watching, SQLite, CLI, and WebView. Extend a shared capability when its users benefit from the same contract. Keep one active schema and interface per capability.
- Keep widget state scoped to its window and key controls by stable IDs. Build controls on the UI thread. Run I/O and process work on cancellable workers and publish via `Window.Update`. Center button labels on both axes and align row content vertically.
- Desktop and headless share a runtime. A host owns its state directory exclusively. A workspace session owns its catalog, watches, provider scope, and work. Check mounted roots and source revisions before reads and writes. Stage writes on the destination volume and return one receipt per admitted operation.
- Providers install, update, disable, and remove through the host under the public SDK. Official and external ZIPs carry a target-specific worker executable. The host starts workers in isolated processes. Check provider and workspace generations at dispatch. Keep provider registrations and saved data scoped.
- Use the bundled viewer for graphics. Scope bindings to the current page and file. Keep file authority and export destinations in Go.
- Publish changed business operations through their discoverable MCP tools. Share handlers between the desktop and MCP and document changed parameters, results, and limits.

## Verification

Build the viewer before Go tests. Set `CGO_ENABLED=0` and use the pinned toolchain. Run focused tests, the consolidated Go suite, and MyGo vet. Use `ui.NewTester` and isolated state for native and headless checks. Respect background-only validation by hiding processes and redirecting output. Package Windows x64 with `node src/build/package.mjs`. Report the tested platforms and remaining acceptance items. Trigger CI when authorized. [Build](docs/current/documents/building.md) · [Testing](docs/current/documents/testing.md)
