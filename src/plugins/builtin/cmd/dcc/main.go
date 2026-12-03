package main

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	worker.Serve("dcc", worker.Actions{Inspect: inspect})
}

func inspect(ctx context.Context, asset worker.Asset) (sdk.Inspection, error) {
	return sdk.Inspection{
		Detail:  strings.ToUpper(strings.TrimPrefix(filepath.Ext(asset.Relative), ".")),
		Preview: asset.SidecarPreview(),
	}, ctx.Err()
}
