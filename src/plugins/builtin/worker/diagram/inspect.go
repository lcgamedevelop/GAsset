package diagram

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func Inspect(ctx context.Context, asset worker.Asset) (sdk.Inspection, error) {
	detail := documents.Header(asset.File)
	if detail == "" {
		return sdk.Inspection{}, errors.New("unrecognized Mermaid document")
	}
	return sdk.Inspection{Detail: detail}, ctx.Err()
}
