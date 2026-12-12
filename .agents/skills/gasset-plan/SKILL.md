---
name: gasset-plan
description: Plan GAsset features and changes to interaction, architecture, or release workflows. Open the requirement, align artboards and the feature mind map before updating class diagrams, and review the design for confirmation.
---

# Plan a GAsset Change

Own steps 1 and 2 of the [requirement delivery workflow](../../../docs/current/documents/development.md#requirement-delivery). Write the requirement and all design artifacts in English. [Repository instructions](../../../AGENTS.md) · [Architecture constraints](../../../docs/current/documents/architecture-constraints.md)

## 1. Analyze, Discuss, and Open the Requirement

Check the current entry points, reusable behavior, and affected callers in the primary checkout. Discuss the problem, usage scenarios, intended outcome, scope, and constraints. Open one Markdown requirement in `docs/plans/documents/` and link it from the [plan index](../../../docs/README.md#plans). Update that record with the current step, artifact links, decisions, and acceptance items. When asked to discuss first, narrow options in conversation and save drafts as requested.

For branching and release plans, inspect the active branch rules and workflow files. Specify the events and paths that test the merge candidate, which event packages or publishes an exact commit, how versions and notes are selected, where the runner stores files, and how retries resume. Include local and remote topic cleanup after merge. Update instructions, contributor guides, and skills affected by the rollout. [Git and dependencies](../../../docs/current/documents/development.md#git-and-dependencies) · [Post-merge branch cleanup](../../../docs/current/documents/development.md#post-merge-branch-cleanup) · [Release rules](../../../docs/current/documents/releasing.md)

## 2. Design, Review, and Confirm

Produce artboards for affected UI paths in `docs/plans/design/` and a proposed feature mind map in `docs/plans/mindmaps/`. Use the artboards to show actions and visible states. Use the mind map to cover rules, outcomes, and failure paths. Cross-check both before drafting or revising the class diagrams. For changes without UI, trace the caller's inputs, outputs, states, and errors through the proposal and mind map. Link the design sources from the requirement. [Artboard guide](../../../docs/current/documents/ui-design.md) · [Directory layout](../../../docs/current/documents/development.md#documentation-layout-and-migration)

Reuse one matching local build across MCP previews, design reviews, and repeated checks. Keep isolated state for different fixtures. Save the evidence and clear temporary preview builds after their checks. [Build reuse](../../../docs/current/documents/building.md#reuse-build-artifacts)

Use two independent review rounds by default, with different people or independent AI conversations. Give each reviewer the requirement, current draft, relevant code, and contracts. Record findings, impact, and revisions.

1. **Product and interaction.** Walk the artboards from entry to result and match each path to the mind map. Check relevant back, empty, pending, failure, and cancel states. Review usage limits from the caller's perspective for foundation changes. Reconcile gaps in the proposal, artboards, and mind map.
2. **Architecture and contracts.** Derive the class diagrams from the reconciled design. Save standalone Mermaid `classDiagram` sources in `docs/plans/class-diagrams/`. Review responsibilities, ownership, dependencies, and key interfaces against the real Go and MyGo entry points, reused contracts, and UI and MCP callers. If this review reveals a missing function or state, update the artboards and mind map before revising the diagrams again.

Add an acceptance review when cross-module work, migration, performance targets, or significant decisions need one. Record the verifiable acceptance items and review conclusions on the requirement. Keep raw findings and evidence in `build/`.

Hand off the same requirement and its linked artboards, mind map, class diagrams, and acceptance items after the user confirms the design version and scope. [Implementation skill](../gasset-implement/SKILL.md)
