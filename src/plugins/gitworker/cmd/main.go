package main

import (
	"context"
	"log"

	"github.com/lcgamedevelop/GAsset/src/plugins/gitworker"
)

func main() {
	if err := gitworker.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
