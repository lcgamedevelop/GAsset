package gitworker

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	git "github.com/go-git/go-git/v5"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

// OpenWorktree enables linked worktrees for the native provider and registration.
func OpenWorktree(path string) (*git.Repository, error) {
	return git.PlainOpenWithOptions(path, &git.PlainOpenOptions{EnableDotGitCommonDir: true})
}

// VerifyWorktreeIdentity pins the worker to the registered directory and Git marker.
func VerifyWorktreeIdentity(directory, expected string) error {
	if expected == "" || !filepath.IsAbs(directory) {
		return sdk.GitInvalidPath
	}
	mount, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer mount.Close()
	marker, err := mount.Lstat(".git")
	if err != nil || !marker.IsDir() && !marker.Mode().IsRegular() {
		return sdk.GitVersionConflict
	}
	actual, err := WorktreeIdentity(mount, marker)
	if err != nil {
		return err
	}
	if actual != expected {
		return sdk.GitVersionConflict
	}
	return nil
}

func WorktreeIdentity(mount *os.Root, marker os.FileInfo) (string, error) {
	worktree, err := mount.Open(".")
	if err != nil {
		return "", err
	}
	defer worktree.Close()
	gitEntry, err := mount.Open(".git")
	if err != nil {
		return "", err
	}
	defer gitEntry.Close()
	now, err := gitEntry.Stat()
	if err != nil || !os.SameFile(marker, now) {
		return "", sdk.GitVersionConflict
	}
	rootIdentity, err := library.FileIdentity(worktree)
	if err != nil {
		return "", err
	}
	markerIdentity, err := library.FileIdentity(gitEntry)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(rootIdentity + "\x00" + markerIdentity))
	return hex.EncodeToString(digest[:]), nil
}
