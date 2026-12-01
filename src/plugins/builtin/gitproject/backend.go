package gitproject

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Backend string

const (
	Git Backend = "git"
	SVN Backend = "svn"
)

func (b Backend) name() Backend {
	if b == "" {
		return Git
	}
	return b
}

func (b Backend) prefix() string { return "gasset." + string(b.name()) + "." }

// repositoryBackend adapts the same workspace operations to a worker's
// command catalog. The project service owns registration and access checks.
type repositoryBackend interface {
	inspect(context.Context, Projects, library.MountedFolder, *os.Root) (string, error)
	request(Projects, sdk.RepositoryRequest) sdk.RepositoryRequest
	action(string) string
	marker() string
}

type gitBackend struct{}
type svnBackend struct{}

func (gitBackend) inspect(ctx context.Context, p Projects, folder library.MountedFolder, root *os.Root) (string, error) {
	return inspectGit(ctx, p, folder, root)
}

func (svnBackend) inspect(ctx context.Context, p Projects, folder library.MountedFolder, root *os.Root) (string, error) {
	marker, err := root.Lstat(".svn")
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotRepository
	}
	if err != nil {
		return "", err
	}
	if !marker.IsDir() {
		return "", ErrPermission
	}
	var result sdk.SvnInspection
	request := p.driver().request(p, sdk.RepositoryRequest{Root: folder.Path})
	err = p.Providers.CallOwned(ctx, p.owner(), "svn_inspect", request, &result, false)
	return result.Identity, backendError(err)
}

func (gitBackend) marker() string { return ".git" }
func (svnBackend) marker() string { return ".svn" }

func (gitBackend) action(action string) string { return action }
func (svnBackend) action(action string) string { return "svn_" + action }

func (gitBackend) request(_ Projects, request sdk.RepositoryRequest) sdk.RepositoryRequest {
	return request
}

func (svnBackend) request(p Projects, request sdk.RepositoryRequest) sdk.RepositoryRequest {
	svn := sdk.SvnRequest{}
	if request.SVN != nil {
		svn = *request.SVN
	}
	svn.Roots = p.mountPaths()
	request.SVN = &svn
	return request
}

func (p Projects) mountPaths() []string {
	roots := make([]string, 0, len(p.Session.Workspace.Roots))
	for _, root := range p.Session.Workspace.Roots {
		physical, err := root.OpenPhysical()
		if err == nil {
			_ = physical.Close()
			roots = append(roots, root.Path)
		}
	}
	return roots
}

func (p Projects) driver() repositoryBackend {
	if p.backend == SVN {
		return svnBackend{}
	}
	return gitBackend{}
}

func (p Projects) registryDocument() string {
	if p.backend == SVN {
		return "svn_repositories"
	}
	return documentName
}

func (p Projects) callRepository(ctx context.Context, repo Registered, action string, request sdk.RepositoryRequest, output any, publishing bool) error {
	request.Root, request.Identity = repo.RootPath, repo.Identity
	driver := p.driver()
	return p.Providers.CallOwned(ctx, p.owner(), driver.action(action), driver.request(p, request), output, publishing)
}

func backendError(err error) error {
	if err == nil {
		return nil
	}
	switch code := sdk.GitError(err.Error()); code {
	case ErrInvalidPath, ErrPathTooLong, ErrPermission, ErrMissing, ErrNotRepository, ErrVersionConflict,
		ErrProviderClosed, sdk.SvnClientUnavailable:
		return code
	}
	return err
}
