//go:build !gasset_worker

package bundles

import "embed"

//go:embed payload/linux-amd64
var payload embed.FS
