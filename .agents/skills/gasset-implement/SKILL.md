---
name: gasset-implement
description: Deliver confirmed GAsset feature, architecture, and release changes. Implement the approved design, verify the feature and package, and move accepted artifacts into the official documentation.
---

# Implement a GAsset Change

Own steps 3 through 5 of the [requirement delivery workflow](../../../docs/current/documents/development.md#requirement-delivery). Continue the same requirement in `docs/plans/documents/`, using its confirmed design and acceptance scope. Reuse confirmation from the current task. [Repository instructions](../../../AGENTS.md) · [Architecture constraints](../../../docs/current/documents/architecture-constraints.md)

## 3. Implement the Confirmed Design

Check the branch and working tree in the primary checkout, then inspect the actual entry points and callers. Implement responsibilities and interfaces from the class diagrams, interaction and layout from the artboards, and feature coverage from the mind map. Use Go for application and provider behavior, MyGo for native UI, and the installed web resources for documents. Publish discoverable MCP for changed business commands and share handlers with UI and shortcuts. Synchronize callers, SDK, schemas, and bindings.

If the work reveals a missing function or state, align the artboards and mind map before updating the class diagrams and code. Explain the impact and confirm the affected decision if it changes approved behavior, public contracts, or architecture boundaries.

## 4. Verify the Feature

Run the relevant repository checks. Have the reviewer exercise the real entry points, capture the affected UI states, and compare them with the confirmed artboards. Walk the mind map to verify each in-scope behavior, result, and recovery path through desktop or MCP as applicable. Record discrepancies, fixes, and retest results on the requirement. Keep raw screenshots and test output under `build/`. [Testing and acceptance](../../../docs/current/documents/testing.md)

Build the affected component for local iteration and reuse a matching host and companion files across feature checks. Record the tested paths. Clear temporary builds after recording their evidence and use a full target package for acceptance. Release CI builds the complete component set for all six targets. [Local component builds](../../../docs/current/documents/building.md#local-component-builds) · [Build reuse](../../../docs/current/documents/building.md#reuse-build-artifacts)

## 5. Verify the Package and Close

Package the source snapshot that passed feature acceptance. Use the documented targets and build command. Launch the produced package with isolated state on the target under test, repeat the key feature paths, and verify the affected bundled files, providers, and dependencies. Record the source snapshot, version, target, artifact path, and result on the requirement. If package verification requires source changes, repeat the affected feature checks before rebuilding and retesting the package. [Build and package](../../../docs/current/documents/building.md) · [Native and packaged checks](../../../docs/current/documents/testing.md)

Validate documentation-only PRs locally. For PRs that trigger CI, verify the current head, base, and tested merge tree against the successful self-hosted test before merging. For authorized branch or release changes, trace each affected trigger to the selected commit, runner-local output, and publication result. A test-only trigger completes at verification. Inspect the actual release and its tag for authorized publications. Follow existing Git, CI, and release authorization. [Pull request validation](../../../docs/current/documents/testing.md#pull-request-validation) · [Release acceptance](../../../docs/current/documents/testing.md#release-acceptance)

After feature and package acceptance, move accepted artifacts from `docs/plans/` to the matching `documents/`, `mindmaps/`, `class-diagrams/`, and `design/` subdirectories in `docs/current/`. Write official material in English from the active code, SDK, UI, and locale resources. Integrate it into the existing guide or [feature map](../../../docs/current/mindmaps/overview.mmd) where that already owns the topic. Update indexes and cross-links, remove superseded plan files and entries, and keep unfinished scope in the proposed subdirectories. Verify the migrated links. [Documentation layout and migration](../../../docs/current/documents/development.md#documentation-layout-and-migration)

After a short-lived topic PR merges, follow the verified branch cleanup procedure and record whether both the local and remote topic refs are gone. Complete cleanup before closing the merged delivery. [Post-merge branch cleanup](../../../docs/current/documents/development.md#post-merge-branch-cleanup)

For branch or release workflow changes, synchronize repository instructions, contributor entry points, the development, testing, building, and release guides, and the skills that route work through them. Report feature acceptance, package acceptance, and remaining verification separately.
