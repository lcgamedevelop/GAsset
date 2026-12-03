package main

import (
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker/diagram"
)

func main() {
	worker.Serve("mind-maps", worker.Actions{Inspect: diagram.Inspect})
}
