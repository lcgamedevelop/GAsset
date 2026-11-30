---
name: gasset-plan
description: Plan GAsset features and changes to interaction, architecture, or release workflows. Review the proposal independently and deliver the applicable diagrams and acceptance scope for confirmation.
---

# Plan a GAsset Change

Use the requested outcome, current code, and contracts to establish scope. Check supported entry points, reusable behavior, and affected callers. If the user asks to discuss first, narrow options and decisions in conversation and save drafts as requested. [Repository instructions](../../../AGENTS.md) · [Architecture constraints](../../../docs/current/architecture-constraints.md)

## Starting Point

- UI changes start with a feature map branch for pages, dialogs, controls, menus, and states, then GAsset artboards for the action paths. Record goals, scope, and constraints in Markdown from the first pass, then add data behavior and acceptance when interaction settles. [Artboard guide](../../../docs/current/ui-design.md)
- Foundation or interface changes start with Markdown covering input, output, state, failures, and affected callers. Add corresponding user entry points to the feature map.
- For branching and release plans, inspect the active branch rules and workflow files. Specify which event tests the merge candidate, which event packages or publishes an exact commit, how versions and notes are selected, where the runner stores files, and how retries resume. Include the instructions, contributor guides, and skills affected by the rollout. [Current development rules](../../../docs/current/development.md) · [Current release rules](../../../docs/current/releasing.md)

## Save the Plan

Use English for all materials. Keep Markdown in `docs/plans/` and class diagrams and artboards in its `class-diagrams/` and `design/` subdirectories. Add proposed UI branches under **Planned Features** in the [feature map](../../../docs/current/mindmaps/overview.mmd). Add links in the [plan index](../../../docs/README.md#plans). Keep local drafts, findings, and evidence in `build/`.

## Review and Iterate

Use two independent review rounds by default, with different people or independent AI conversations. Give each reviewer the requirement, current draft, relevant code, and contracts. Record findings, impact, and revisions.

1. **Product and interaction.** Walk entry to result, including controls, back, empty, pending, failure, and cancel. For foundations, review inputs, outputs, and usage limits from a caller's perspective. Update the feature map branch, artboards, and prose.
2. **Architecture and contracts.** Trace actual callers and verify Go package and MyGo ownership, supported entry reuse, ownership, consistency, and UI/MCP. Update the plan, then class diagrams.
3. **Acceptance review when needed.** Check affected scenarios and evidence for cross-module work, data migration, performance targets, and key decision changes. Resolve findings before finalizing.

## Implementation Handoff

Deliver standalone Mermaid `classDiagram` sources with responsibilities, ownership, dependencies, and key interfaces. Include the matching plan, feature map branch, artboards, verifiable acceptance scope, and completed review results. Proceed with [implementation](../gasset-implement/SKILL.md) after user confirmation of that version and scope.
