//go:build gasset_worker || !(darwin || linux || windows) || !(amd64 || arm64)

package bundles

import "embed"

var payload embed.FS
