# Development and Maintenance

## Workflow

Check the active branch, worktree, and the entry point affected by the change. Follow [repository instructions](../../AGENTS.md), [architecture constraints](architecture-constraints.md), and [acceptance](testing.md). Use Go and MyGo for native behavior. Use the bundled viewer for the document surface.

Keep source under `src/`. Use `app` for composition, `framework` for shared services, `plugins` for providers, `sdk` for public contracts, `viewer` for browser resources, and `build` for packaging. Use `gofmt`. Test through public operations where practical. Keep user labels in locale resources.

## Build and Validation

Use the Go version pinned in `go.mod`, Node.js, and the viewer lockfile. Build the viewer, run affected tests while developing, and run the consolidated suite and MyGo vet after implementation. Use isolated state and record native platform acceptance. Publish artifacts under ignored `build/`. [Build](building.md) · [Testing](testing.md)

## Git and Dependencies

- Start a topic branch from `main` and open a pull request. Give each commit one objective and use rebase and merge to preserve the individual commits on the linear main history. Include one version update per merged pull request. [Commit and version rules](releasing.md)
- Wait for the self-hosted **Linux full suite** check on the pull request's current merge candidate before merging. Use a trusted repository branch for the validation run. [Pull request validation](testing.md#pull-request-validation)
- After a pull request merges, verify the topic branch tip against the merged pull request's head. Delete the topic branch on the remote and locally.
- Commits, pushes, merges, and rewrites of pushed history require explicit authorization. Use `--force-with-lease` with a verified old commit when authorized to rewrite.
- Pin Go dependencies in `go.mod` and `go.sum`. Use the viewer lockfile for Node.js dependencies and pin CI actions to full commits.
- Keep artifacts, generated code, credentials, machine paths, and raw results out of Git.

## Documentation

### Documentation Layout and Migration

| Material | Proposed | Official |
| --- | --- | --- |
| Markdown | `docs/plans/` | `docs/current/` |
| Class diagrams | `docs/plans/class-diagrams/` | `docs/current/class-diagrams/` |
| UI artboards | `docs/plans/design/` | `docs/current/design/` |
| Feature map | **Planned Features** | Current branches in `docs/current/mindmaps/overview.mmd` |

Promote confirmed and implemented behavior and matching artifacts to their official locations. Repair indexes and cross-links and remove superseded plan entries. Split partially implemented plans and keep pending scope under plans. Keep review notes and one-off evidence under `build/`. [Documentation index](../README.md)

### Content Standards

Keep the English project overview in `README.md` and its Simplified Chinese edition in `README.zh-CN.md`. Write the remaining documentation and diagram labels in English. Link to the owning implementation and describe inputs, results, failures, and verified limits. Describe planned work in its own proposal.
