---
name: gasset-implement
description: Implement confirmed GAsset feature, architecture, and release workflow plans. Migrate affected guides and skills and validate the active behavior.
---

# Implement a GAsset Change

Use the confirmed plan, diagrams, and acceptance scope. Reuse confirmation from the current task. If implementation requires changing approved behavior, public contracts, or architecture boundaries, explain the impact and confirm the affected decision. [Repository instructions](../../../AGENTS.md) · [Architecture constraints](../../../docs/current/architecture-constraints.md)

## 1. Implement

Check branch, working tree, actual entry points, and callers. Use Go for application and provider behavior, MyGo for native UI, and bundled web resources for documents. Publish discoverable MCP for changed business commands and share handlers with UI and shortcuts. Synchronize callers, SDK, schemas, and bindings.

## 2. Update Official Documentation

Use current code, SDK, TS UI, and English locale resources. Keep repository documentation and diagrams in English.

1. Move implemented class diagrams and artboards into their [official directories](../../../docs/current/development.md#documentation-layout-and-migration). Update the [feature map](../../../docs/current/mindmaps/overview.mmd) by moving implemented entries from **Planned Features** to the current branches. Merge existing topics and remove migrated plan sources.
2. Promote behavior, instructions, parameters, limits, MCP contracts, and acceptance methods into `docs/current/`. Check diagrams, guides, and indexes for cross-links.
3. Remove completed plan Markdown and index entries when the official docs cover them. Keep pending scope and sources for partial plans. Store review and one-off evidence in `build/`.
4. For branch or release workflow changes, synchronize repository instructions, contributor entry points, the development, testing, building, and release guides, and the skills that route work through them. Document the active behavior after its matching validation. [Git and documentation ownership](../../../docs/current/development.md)

## 3. Validate and Deliver

Validate the matching implementation against confirmed scope. Have the reviewer follow key paths from the updated docs and check entry, result, and MCP behavior. Run the repository's relevant builds and checks and report implementation, acceptance, and open verification separately. Follow repository authorization for Git and CI. [Testing and acceptance](../../../docs/current/testing.md) · [Development and maintenance](../../../docs/current/development.md)

For authorized branch or release changes, verify the current pull request head, base, and tested merge tree against the successful self-hosted test before merging. Trace each affected trigger to the selected commit, runner-local output, and publication result. A test-only trigger completes at verification. Inspect the actual release and its tag for authorized publications. [Release acceptance](../../../docs/current/testing.md#release-acceptance)
