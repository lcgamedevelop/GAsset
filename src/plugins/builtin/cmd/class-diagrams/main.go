package main

import (
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/worker/diagram"
)

func main() {
	worker.Serve("class-diagrams", worker.Actions{Inspect: diagram.Inspect, Comparison: "class"})
}
