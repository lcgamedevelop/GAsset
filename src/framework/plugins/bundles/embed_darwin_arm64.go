//go:build !gasset_worker

package bundles

import "embed"

//go:embed payload/darwin-arm64
var payload embed.FS
