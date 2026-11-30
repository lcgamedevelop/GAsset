# Dev and Main Release Workflow Rollout

The workflow implementation, policies, and diagrams are in the current documentation. This plan tracks activation and live GitHub acceptance. [Release guide](../current/releasing.md) · [Workflow component diagram](../current/class-diagrams/dev-main-release-flow.mmd)

## Activation

1. Use an authorized setup PR into the default `main` to land the workflow and documentation. Confirm the exact merge candidate passes **Linux full suite** on `GSVPS2`.
2. Create the remote `dev` branch from that verified `main` tip. The setup PR does not advance the shipping version. The last published stable release remains the first promotion's version baseline.
3. Verify the ordinary topic PR into `dev` and the on-demand six-target preview on `dev`. Confirm the topic merge triggers source integration and tests, with preview packages produced by the manual dispatch.
4. On the first authorized stable promotion, prepare the release version and merge a verified `dev` PR into `main` with a merge commit. Verify the recorded test, pinned commit, all six packages, and published tag. Check that each run retains intermediate data on the runner.

Record the PR, CI run identifiers, and observed release evidence under ignored `build/`. Retire this entry after the live acceptance. [Release acceptance](../current/testing.md#release-acceptance)
