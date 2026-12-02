package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin"
)

func main() {
	id := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if err := builtin.Run(id); err != nil {
		log.Fatal(err)
	}
}
