package main

import (
	"context"
	"io"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/previewmedia"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	worker.Serve("image-thumbnails", worker.Actions{Inspect: inspect, Thumbnail: thumbnail, Comparison: "image"})
}

func inspect(_ context.Context, asset worker.Asset) (sdk.Inspection, error) {
	config, format, err := media.Dimensions(io.LimitReader(asset.File, 8<<20))
	if err != nil {
		return sdk.Inspection{}, err
	}
	return sdk.Inspection{Detail: strings.ToUpper(format), Width: config.Width, Height: config.Height}, nil
}

func thumbnail(ctx context.Context, request sdk.ThumbnailRequest) (sdk.ThumbnailResult, error) {
	return previewmedia.Render(ctx, request, true)
}
