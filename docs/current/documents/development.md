# Development and Maintenance

## Workflow

Use the primary checkout and check its active branch and the affected entry point. Follow [repository instructions](../../../AGENTS.md), [architecture constraints](architecture-constraints.md), and [acceptance](testing.md). Use Go and MyGo for native behavior. Use the installed viewer assets for the document surface.

Keep source under `src/`. Use `app` for composition, `framework` for shared services, `plugins` for providers, `sdk` for public contracts, `viewer` for browser resources, and `build` for packaging. Use `gofmt`. Test through public operations where practical. Keep user labels in locale resources.

### Requirement Delivery

Use one requirement record from discussion through closure. Keep its current step, design links, decisions, and acceptance results in the record so work can resume from that step. The planning skill owns steps 1 and 2. The implementation skill continues the same record through steps 3 to 5. [Planning skill](../../../.agents/skills/gasset-plan/SKILL.md) · [Implementation skill](../../../.agents/skills/gasset-implement/SKILL.md)

1. **Analyze, discuss, and open the requirement.** Agree on the problem, scenarios, expected outcome, and scope. Open the Markdown record in `docs/plans/documents/` and add it to the plan index.
2. **Design and confirm.** Produce the feature mind map and the artboards for affected UI paths first. Reconcile the paths and states with the required behavior in the mind map. Use that design to draft or update the class diagrams. Review the design and get confirmation of the linked design version and acceptance scope before implementation. [Artifact locations](#documentation-layout-and-migration)
3. **Implement the confirmed design.** Follow the class diagrams for responsibilities and interfaces, the artboards for UI and interaction, and the mind map for feature coverage.
4. **Verify the feature.** Exercise the real entry points. Compare the implemented UI with the artboards and the covered behavior with the mind map. Record discrepancies, fixes, and retest results. [Testing](testing.md)
5. **Verify the package.** Package the same verified source snapshot and run the final artifact with isolated state on the target under test. Repeat the key feature paths and check affected bundled dependencies. Record the version, source snapshot, target, artifact path, and result. [Building and packaging](building.md)

After the two acceptance steps pass, move accepted artifacts to their official subdirectories and repair the references. Keep unfinished scope in the plan. When the topic PR merges, complete local and remote branch cleanup before closing delivery. [Documentation layout and migration](#documentation-layout-and-migration) · [Post-merge branch cleanup](#post-merge-branch-cleanup)

## Build and Validation

Use the Go version pinned in `go.mod`, Node.js, and the viewer lockfile. Prepare the viewer and development layout before tests. Use component builds for local iteration and the complete target package for acceptance. Run the consolidated suite and MyGo vet after implementation. Record native platform acceptance and keep artifacts under ignored `build/`. [Build](building.md) · [Build reuse](building.md#reuse-build-artifacts) · [Testing](testing.md)

## Git and Dependencies

- Start ordinary topics from `dev` and target `dev` in the pull request. Use rebase and merge for short-lived topics. Give each commit one objective and keep the base version for ordinary work. [Commit and version rules](releasing.md)
- Before merging a documentation-only PR, check its local validation. For other PRs, compare the successful self-hosted **Linux full suite** to the current head and base. Refresh the test when either changes. Maintainers verify the applicable checks. [Pull request validation](testing.md#pull-request-validation)
- Open `dev` into `main` when the complete `dev` candidate is ready. Use **Create a merge commit** to preserve its ancestry and trigger the automatic stable release. Keep both long-lived branches. Production hotfixes use a `hotfix/` topic from `main`, the same pre-merge check, the manual stable entry, and a synchronization back to `dev`. [Release workflow](releasing.md#build-and-publish)
- Commits, pushes, merges, and rewrites of pushed history require explicit authorization. Use `--force-with-lease` with a verified old commit when authorized to rewrite.
- Pin Go dependencies in `go.mod` and `go.sum`. Use the viewer lockfile for Node.js dependencies and pin CI actions to full commits.
- Keep artifacts, generated code, credentials, machine paths, and raw results out of Git.

The setup PR enabled the release workflow at merge commit `44bc0e4` after **Linux full suite** passed on `GSVPS2`. The team created `dev` from that verified commit. The first topic PR into `dev` passed the same suite and merged through the ordinary topic path. [Setup PR](https://github.com/lcgamedevelop/GAsset/pull/75) · [Setup check](https://github.com/lcgamedevelop/GAsset/actions/runs/46367733250) · [Topic PR](https://github.com/lcgamedevelop/GAsset/pull/76) · [Topic check](https://github.com/lcgamedevelop/GAsset/actions/runs/46373721350)

Live acceptance of the first preview and automatic stable promotion remains tracked in the plan. [Release workflow live acceptance](../../plans/documents/dev-main-release-rollout.md)

### Post-Merge Branch Cleanup

Clean up short-lived topic branches after their pull request merges. Keep long-lived branches such as `dev` and `main`.

1. Confirm the pull request is merged and check the local and remote topic tips against the merged pull request head. Preserve and report any branch with work that the merge did not include.
2. If the worktree is still on the topic, switch to its up-to-date target branch. Delete the verified remote topic branch if it still exists, then delete the verified local topic branch.
3. Confirm the topic ref is absent both locally and on the remote. Refresh stale remote-tracking refs. An automatically deleted remote branch passes this check once its absence is verified. Record the cleanup result in the delivery handoff.

## Documentation

### Documentation Layout and Migration

| Material | Proposed | Official |
| --- | --- | --- |
| Markdown | [`docs/plans/documents/`](../../plans/documents/) | [`docs/current/documents/`](./) |
| Mind maps | [`docs/plans/mindmaps/`](../../plans/mindmaps/) | [`docs/current/mindmaps/`](../mindmaps/) |
| Class diagrams | [`docs/plans/class-diagrams/`](../../plans/class-diagrams/) | [`docs/current/class-diagrams/`](../class-diagrams/) |
| UI artboards | [`docs/plans/design/`](../../plans/design/) | [`docs/current/design/`](../design/) |

After acceptance, move the implemented documents and matching artifacts to their corresponding official subdirectories. Integrate accepted material into the existing guide or [feature map](../mindmaps/overview.mmd) when it already covers the topic. Update the [documentation index](../../README.md) and cross-links, and remove superseded plan files and entries. Split partially implemented plans and keep pending scope under plans. Keep review notes and one-off evidence under `build/`.

When branch or release behavior changes, update the repository instructions, contributor entry points, current CI and release guides, and the planning and implementation skills together. Link each guide to its workflow and use the actual check or run output to verify the new instructions. [Planning skill](../../../.agents/skills/gasset-plan/SKILL.md) · [Implementation skill](../../../.agents/skills/gasset-implement/SKILL.md)

### Content Standards

Keep the English project overview in `README.md` and its Simplified Chinese edition in `README.zh-CN.md`. Write the remaining documentation and diagram labels in English. Link to the owning implementation and describe inputs, results, failures, and verified limits. Describe planned work in its own proposal.
