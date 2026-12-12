package main

import (
	"context"
	"path/filepath"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	worker.Serve("unity", worker.Actions{Inspect: inspect})
}

func inspect(ctx context.Context, asset worker.Asset) (sdk.Inspection, error) {
	result := sdk.Inspection{Preview: asset.SidecarPreview()}
	for folder := filepath.Dir(asset.Relative); filepath.IsLocal(folder); folder = filepath.Dir(folder) {
		_, version := asset.Root.Stat(filepath.Join(folder, "ProjectSettings", "ProjectVersion.txt"))
		assets, hasAssets := asset.Root.Stat(filepath.Join(folder, "Assets"))
		if version == nil && hasAssets == nil && assets.IsDir() {
			result.Project = filepath.Base(filepath.Join(asset.Root.Name(), folder))
			break
		}
		if folder == "." {
			break
		}
	}
	return result, ctx.Err()
}
