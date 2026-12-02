//go:build !gasset_worker

package bundles

import "embed"

//go:embed payload/windows-arm64
var payload embed.FS
