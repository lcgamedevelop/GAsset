# List and Tree Views for Git File Changes

- **Issue** [#101](https://github.com/lcgamedevelop/GAsset/issues/101)
- **Current step** Requirement opened for design review.

## Request

Add List and Tree modes to Git File changes, matching the existing Changed files panel in Commit history (#78). Both Unstaged and Staged currently show flat paths, which makes changes across nested folders harder to scan.

## Expected behavior

- Put a shared List / Tree switch above the two sections. Keep Unstaged and Staged separate in both modes.
- List shows repository-relative paths. Tree groups files into expandable folders independently in each section.
- Keep the selected file and its comparison when switching modes. Identify the selection by path and staging state so the same file can appear independently in both sections.
- Keep Stage and Unstage available on file rows in either mode. Folder rows expand or collapse. Keep the change label and the existing commit form.

## Acceptance

- Check nested folders, empty sections, and the same path modified in both the index and worktree.
- Verify each row still opens its correct comparison and that staging or unstaging refreshes the sections without losing the commit draft.
- Check compact width and read-only connections using the existing Git behavior. Reuse the Commit history file-tree presentation where it fits.

Scope is the Git desktop File changes view. The stage, unstage, diff, and commit operations use their existing contracts.


## Existing Implementation

- [Working tree sections](../../../src/app/desktop/git_file_changes.go) own staging actions and the inline commit form.
- [Commit file views](../../../src/app/desktop/git_commit_files.go) already provide the List / Tree switch and group files by repository-relative folder.
- [Git workflow](../../current/documents/plugins/git.md) defines the staged and unstaged comparisons and the existing write behavior.
