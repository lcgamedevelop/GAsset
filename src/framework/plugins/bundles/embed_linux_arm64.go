//go:build !gasset_worker

package bundles

import "embed"

//go:embed payload/linux-arm64
var payload embed.FS
