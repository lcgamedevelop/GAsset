package documents

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type CompileOptions struct {
	Dark        bool
	Screen      string
	AllScreens  bool
	Palette     preferences.Palette
	PermitAsset func(root, relative string) bool
}

type Screen struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type PaletteIdentity struct {
	ID       string `json:"id"`
	Mode     string `json:"mode"`
	Revision string `json:"revision"`
}

// IdentifyPalette binds a scene to the exact palette selected before compilation.
func IdentifyPalette(palette preferences.Palette) PaletteIdentity {
	var rgb [45]byte
	for index, color := range palette.Colors {
		rgb[index*3], rgb[index*3+1], rgb[index*3+2] = byte(color>>16), byte(color>>8), byte(color)
	}
	return PaletteIdentity{ID: palette.ID, Mode: palette.Mode, Revision: fmt.Sprintf("%x", sha256.Sum256(rgb[:]))}
}

type CompileResult struct {
	Body    string
	Screens []Screen
	Palette *PaletteIdentity
}

type CompileInput struct {
	CompileOptions
	Body      string
	ReadAsset func(ctx context.Context, root, path string, limit int) ([]byte, error)
}

// Compiler produces a self-contained SVG from a registered source format.
type Compiler func(context.Context, CompileInput) (CompileResult, error)

type Compilers map[string]Compiler

type Dependency struct {
	root   library.Root
	path   string
	limit  int
	digest [sha256.Size]byte
}

func (d Dependency) Source() (library.Root, string, [sha256.Size]byte) {
	return d.root, d.path, d.digest
}

func (d Dependency) Current(ctx context.Context) bool {
	data, err := readAsset(ctx, d.root, d.path, d.limit)
	return err == nil && sha256.Sum256(data) == d.digest
}

// Prepare keeps off-process renderers independent of workspace filesystem authority.
func (compilers Compilers) Prepare(ctx context.Context, kind string, data []byte, workspace library.Workspace, sourceRoot library.Root, options CompileOptions) (Source, []Dependency, error) {
	source := Source{Kind: kind, Body: string(data)}
	if kind == "image" {
		body, err := media.DataURL(data)
		source.Body = body
		return source, nil, err
	}
	compile := compilers[kind]
	if compile == nil {
		return source, nil, nil
	}
	var dependencies []Dependency
	mounts := make(map[string]library.Root, len(workspace.Roots))
	for _, root := range workspace.Roots {
		mounts[root.ID] = root
	}
	input := CompileInput{Body: source.Body, CompileOptions: options,
		ReadAsset: func(ctx context.Context, rootID, path string, limit int) ([]byte, error) {
			if rootID == "" {
				rootID = sourceRoot.ID
			}
			mount, ok := mounts[rootID]
			if !ok || options.PermitAsset != nil && !options.PermitAsset(rootID, path) {
				return nil, errors.New("asset root is outside the workspace")
			}
			var data []byte
			var err error
			if options.PermitAsset != nil {
				file, openErr := mount.OpenRegularFile(path)
				if openErr != nil {
					return nil, openErr
				}
				data, err = io.ReadAll(io.LimitReader(file, int64(limit)+1))
				_ = file.Close()
				if err == nil && len(data) > limit {
					err = errors.New("preview dependency exceeds its read budget")
				}
			} else {
				data, err = readAsset(ctx, mount, path, limit)
			}
			if err == nil {
				dependencies = append(dependencies, Dependency{root: mount, path: path, limit: limit, digest: sha256.Sum256(data)})
			}
			return data, err
		},
	}
	rendered, err := compile(ctx, input)
	return Source{Kind: "svg", Body: rendered.Body, Screens: rendered.Screens, Palette: rendered.Palette}, dependencies, err
}

func readAsset(ctx context.Context, mount library.Root, path string, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Use the same mounted-root reader for the initial dependency and its later revision check.
	return mount.ReadBounded(ctx, path, limit)
}

// ReadSource loads the exact catalog revision before starting document processing.
func ReadSource(ctx context.Context, root library.Root, entry library.Entry) ([]byte, error) {
	if entry.Size > SourceLimit {
		return nil, errors.New("source exceeds the preview size limit")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mount, err := os.OpenRoot(root.Path)
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	file, err := mount.Open(filepath.FromSlash(entry.Relative))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if stat, err := file.Stat(); err != nil || !stat.Mode().IsRegular() || stat.Size() != entry.Size ||
		stat.ModTime().UnixNano() != entry.Modified {
		return nil, errors.New("file changed; refresh the library")
	}
	data, err := io.ReadAll(io.LimitReader(file, SourceLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > SourceLimit {
		return nil, errors.New("source exceeds the preview size limit")
	}
	return data, ctx.Err()
}
