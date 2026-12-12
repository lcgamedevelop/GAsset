package gitworker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-git/go-billy/v5"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type ignoredDirectoryGuard struct{ billy.Filesystem }

func (fs ignoredDirectoryGuard) ReadDir(name string) ([]os.FileInfo, error) {
	if filepath.Clean(name) == "generated" {
		return nil, fmt.Errorf("status entered the ignored directory %q", name)
	}
	return fs.Filesystem.ReadDir(name)
}

func TestGitStatusPrunesIgnoredDirectoriesAndKeepsTrackedFiles(t *testing.T) {
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const tracked = "tracked/retained.bin"
	write(tracked, "original")
	if _, err := worktree.Add(tracked); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("Track one file", &git.CommitOptions{
		Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	write(".gitignore", "/generated/\n/tracked/\n/cache/*\n!/cache/keep/\n")
	write("generated/old/deep/file", "ignored")
	write("tracked/local.bin", "ignored")
	write("cache/drop/item", "ignored")
	write("cache/keep/item", "visible")
	write(tracked, "modified file")
	staged, err := repo.Storer.Index()
	if err != nil {
		t.Fatal(err)
	}
	worktree.Filesystem = ignoredDirectoryGuard{worktree.Filesystem}
	status, err := statusWorktree(t.Context(), worktree, staged)
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 3 || status[tracked] == nil || status[tracked].Worktree != git.Modified ||
		status["cache/keep/item"] == nil || status["cache/keep/item"].Worktree != git.Untracked {
		t.Fatalf("expected the ignore file, tracked edit and exception: %+v", status)
	}
}

func TestGitStatusAndDiffUseSeparateIndexAndWorktree(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, empty, err := gitHistory(ctx, nil, sdk.RepositoryRequest{Root: root}); err != nil || len(empty.Commits) != 0 {
		t.Fatalf("unborn history = %+v, %v", empty, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	const name = "tracked.txt"
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stage := func() {
		t.Helper()
		if _, err := worktree.Add(name); err != nil {
			t.Fatal(err)
		}
	}
	write("base\n")
	stage()
	commit, err := worktree.Commit("Fixture", &git.CommitOptions{
		Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	write("staged edit\n")
	stage()
	write("unstaged edit\n")
	_, status, err := gitStatus(ctx, nil, sdk.RepositoryRequest{Root: root})
	if err != nil || status.Head != commit.String() || len(status.Changes) != 2 ||
		status.Changes[0].Staged || !status.Changes[1].Staged || status.Changes[0].Path != name || status.Changes[1].Path != name {
		t.Fatalf("both changes = %+v, %v", status, err)
	}
	_, staged, err := gitDiff(ctx, nil, sdk.RepositoryRequest{Root: root, File: name, Staged: true})
	if err != nil || staged.Before != "base\n" || staged.After != "staged edit\n" {
		t.Fatalf("staged diff = %+v, %v", staged, err)
	}
	_, unstaged, err := gitDiff(ctx, nil, sdk.RepositoryRequest{Root: root, File: name})
	if err != nil || unstaged.Before != "staged edit\n" || unstaged.After != "unstaged edit\n" {
		t.Fatalf("unstaged diff = %+v, %v", unstaged, err)
	}
}

func TestGitStatusHandlesSymlinkPlaceholders(t *testing.T) {
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	setSymlinks := func(value string) {
		t.Helper()
		cfg, err := repo.Config()
		if err != nil {
			t.Fatal(err)
		}
		cfg.Raw.Section("core").SetOption("symlinks", value)
		if err := repo.SetConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, target string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(target), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stageLink := func(name, target string) {
		t.Helper()
		write(name, target)
		if _, err := worktree.Add(name); err != nil {
			t.Fatal(err)
		}
		staged, err := repo.Storer.Index()
		if err != nil {
			t.Fatal(err)
		}
		entry, err := staged.Entry(name)
		if err != nil {
			t.Fatal(err)
		}
		entry.Mode = filemode.Symlink
		if err := repo.Storer.SetIndex(staged); err != nil {
			t.Fatal(err)
		}
	}
	const baseTarget = "folder/base"
	const editedTarget = "folder/edit"
	setSymlinks("false")
	for _, name := range []string{"clean-link", "deleted-link", "edited-link", "staged-link"} {
		stageLink(name, baseTarget)
	}
	if _, err := worktree.Commit("Fixture", &git.CommitOptions{
		Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "deleted-link")); err != nil {
		t.Fatal(err)
	}
	write("edited-link", editedTarget)
	stageLink("staged-link", "folder/staged")

	readChanges := func(t *testing.T) []sdk.Change {
		t.Helper()
		_, status, err := gitStatus(t.Context(), nil, sdk.RepositoryRequest{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		return status.Changes
	}
	want := []sdk.Change{
		{Path: "deleted-link", Status: "Deleted", Removed: true},
		{Path: "edited-link", Status: "Modified"},
		{Path: "staged-link", Status: "Modified", Staged: true},
	}
	t.Run("placeholder checkout", func(t *testing.T) {
		if changes := readChanges(t); !slices.Equal(changes, want) {
			t.Fatalf("changes = %+v, want %+v", changes, want)
		}
		_, diff, err := gitDiff(t.Context(), nil, sdk.RepositoryRequest{Root: root, File: "edited-link"})
		if err != nil || diff.Before != baseTarget || diff.After != editedTarget {
			t.Fatalf("edited link diff = %+v, %v", diff, err)
		}
	})
	t.Run("without a Git executable", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if changes := readChanges(t); !slices.Equal(changes, want) {
			t.Fatalf("changes = %+v, want %+v", changes, want)
		}
	})
	t.Run("symlinks enabled", func(t *testing.T) {
		setSymlinks("true")
		changes := readChanges(t)
		if !slices.Contains(changes, sdk.Change{Path: "clean-link", Status: "Modified"}) {
			t.Fatalf("the type replacement was missing from %+v", changes)
		}
	})
	t.Run("included config without a Git executable", func(t *testing.T) {
		setSymlinks("false")
		cfg, err := repo.Config()
		if err != nil {
			t.Fatal(err)
		}
		cfg.Raw.Section("include").SetOption("path", "symlinks.config")
		write(".git/symlinks.config", "[core]\n\tsymlinks = true\n")
		if err := repo.SetConfig(cfg); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", t.TempDir())
		if changes := readChanges(t); !slices.Contains(changes, sdk.Change{Path: "clean-link", Status: "Modified"}) {
			t.Fatalf("an unresolved setting hid the type replacement from %+v", changes)
		}
	})
}
