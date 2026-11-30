package gitworker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitComparisonCapturesSourceAndAssetsFromEachVersion(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	working, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	mount, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	marker, err := mount.Lstat(".git")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := WorktreeIdentity(mount, marker)
	if err != nil {
		t.Fatal(err)
	}
	const document, asset = "view.uipreview", "asset.txt"
	write := func(version string, stage bool) {
		t.Helper()
		for path, value := range map[string]string{document: "view " + version, asset: "asset " + version} {
			if err := os.WriteFile(filepath.Join(root, path), []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
			if stage {
				if _, err := working.Add(path); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	commit := func(version string) string {
		t.Helper()
		write(version, true)
		oid, err := working.Commit(version, &git.CommitOptions{Author: &object.Signature{Name: "Fixture", Email: "fixture@example.test"}})
		if err != nil {
			t.Fatal(err)
		}
		return oid.String()
	}
	commit("first")
	head := commit("HEAD")
	write("index", true)
	write("worktree", false)
	var staged sdk.GitSnapshotVersion
	for _, pair := range []struct {
		oid           string
		staged        bool
		before, after string
	}{
		{head, false, "first", "HEAD"},
		{"", true, "HEAD", "index"},
		{"", false, "index", "worktree"},
	} {
		scratch := t.TempDir()
		_, result, err := captureGitComparison(ctx, nil, sdk.GitCaptureRequest{
			RepositoryRequest: sdk.RepositoryRequest{Root: root, Identity: identity, File: document, Staged: pair.staged, Revision: pair.oid},
			Scratch:           scratch,
		})
		if err != nil {
			t.Fatal(err)
		}
		if pair.staged {
			staged = result.After.Version
		}
		for _, side := range []struct {
			name, version string
			snapshot      sdk.GitSnapshotSide
		}{{"before", pair.before, result.Before}, {"after", pair.after, result.After}} {
			body, err := os.ReadFile(filepath.Join(scratch, side.name))
			if err != nil || string(body) != "view "+side.version || side.snapshot.State != "present" {
				t.Fatalf("%s snapshot of %s: %q, %+v, %v", side.name, side.version, body, side.snapshot, err)
			}
			destination := filepath.Join(scratch, "asset-"+side.name)
			_, _, err = readGitComparisonAsset(ctx, nil, sdk.GitComparisonAssetRequest{
				Root: root, Identity: identity, Version: side.snapshot.Version, Path: asset, Destination: destination, Limit: 128,
			})
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(destination)
			if err != nil || string(data) != "asset "+side.version {
				t.Fatalf("asset from %s: %q, %v", side.version, data, err)
			}
		}
	}
	write("new-index", true)
	if _, _, err := readGitComparisonAsset(ctx, nil, sdk.GitComparisonAssetRequest{
		Root: root, Identity: identity, Version: staged, Path: asset, Limit: 128,
	}); !errors.Is(err, sdk.GitVersionConflict) {
		t.Fatalf("old staged snapshot resolved a new index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.uipreview"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, result, err := captureGitComparison(ctx, nil, sdk.GitCaptureRequest{
		RepositoryRequest: sdk.RepositoryRequest{Root: root, Identity: identity, File: "new.uipreview"}, Scratch: t.TempDir(),
	})
	if err != nil || result.Before.State != "missing" || result.After.State != "present" || result.After.Size != 0 {
		t.Fatalf("empty and absent snapshots were conflated: %+v, %v", result, err)
	}
}
