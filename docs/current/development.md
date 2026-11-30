# Development and Maintenance

## Workflow

Check the active branch, worktree, and the entry point affected by the change. Follow [repository instructions](../../AGENTS.md), [architecture constraints](architecture-constraints.md), and [acceptance](testing.md). Use Go and MyGo for native behavior. Use the bundled viewer for the document surface.

Keep source under `src/`. Use `app` for composition, `framework` for shared services, `plugins` for providers, `sdk` for public contracts, `viewer` for browser resources, and `build` for packaging. Use `gofmt`. Test through public operations where practical. Keep user labels in locale resources.

## Build and Validation

Use the Go version pinned in `go.mod`, Node.js, and the viewer lockfile. Build the viewer, run affected tests while developing, and run the consolidated suite and MyGo vet after implementation. Use isolated state and record native platform acceptance. Publish artifacts under ignored `build/`. [Build](building.md) · [Testing](testing.md)

## Git and Dependencies

- Start ordinary topics from `dev` and target `dev` in the pull request. Use rebase and merge for short-lived topics. Give each commit one objective and keep the base version for ordinary work. [Commit and version rules](releasing.md)
- Before merging, compare the successful self-hosted **Linux full suite** to the current PR head and base. Refresh the test when either changes. The current repository uses maintainer verification of the check. [Pull request validation](testing.md#pull-request-validation)
- Open `dev` into `main` when the complete `dev` candidate is ready. Use **Create a merge commit** to preserve its ancestry and trigger the automatic stable release. Keep both long-lived branches. Production hotfixes use a `hotfix/` topic from `main`, the same pre-merge check, the manual stable entry, and a synchronization back to `dev`. [Release workflow](releasing.md#build-and-publish)
- After a short-lived topic merges, verify its tip against the merged pull request's head, then delete the topic locally and remotely.
- Commits, pushes, merges, and rewrites of pushed history require explicit authorization. Use `--force-with-lease` with a verified old commit when authorized to rewrite.
- Pin Go dependencies in `go.mod` and `go.sum`. Use the viewer lockfile for Node.js dependencies and pin CI actions to full commits.
- Keep artifacts, generated code, credentials, machine paths, and raw results out of Git.

For initial adoption, merge the CI setup through a checked PR into the default `main`, then create `dev` from that verified tip. Use the last published stable release as the baseline for the first promotion. [Rollout acceptance](../plans/dev-main-release-rollout.md)

## Documentation

### Documentation Layout and Migration

| Material | Proposed | Official |
| --- | --- | --- |
| Markdown | `docs/plans/` | `docs/current/` |
| Class diagrams | `docs/plans/class-diagrams/` | `docs/current/class-diagrams/` |
| UI artboards | `docs/plans/design/` | `docs/current/design/` |
| Feature map | **Planned Features** | Current branches in `docs/current/mindmaps/overview.mmd` |

Promote confirmed and implemented behavior and matching artifacts to their official locations. Repair indexes and cross-links and remove superseded plan entries. Split partially implemented plans and keep pending scope under plans. Keep review notes and one-off evidence under `build/`. [Documentation index](../README.md)

When branch or release behavior changes, update the repository instructions, contributor entry points, current CI and release guides, and the planning and implementation skills together. Link each guide to its workflow and use the actual check or run output to verify the new instructions. [Planning skill](../../.agents/skills/gasset-plan/SKILL.md) · [Implementation skill](../../.agents/skills/gasset-implement/SKILL.md)

### Content Standards

Keep the English project overview in `README.md` and its Simplified Chinese edition in `README.zh-CN.md`. Write the remaining documentation and diagram labels in English. Link to the owning implementation and describe inputs, results, failures, and verified limits. Describe planned work in its own proposal.
