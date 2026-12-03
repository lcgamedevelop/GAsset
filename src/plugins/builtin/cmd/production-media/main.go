package main

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/previewmedia"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	worker.Serve("production-media", worker.Actions{Thumbnail: thumbnail})
}

func thumbnail(ctx context.Context, request sdk.ThumbnailRequest) (sdk.ThumbnailResult, error) {
	return previewmedia.Render(ctx, request, false)
}
