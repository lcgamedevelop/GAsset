//go:build !gasset_worker

package bundles

import "embed"

//go:embed payload/windows-amd64
var payload embed.FS
