package sdk

const ThumbnailCapability = "thumbnail"

const ThumbnailInputLimit = 128 << 20
const ThumbnailOutputLimit = 1 << 20

// ThumbnailRequest refers only to host-staged files. A thumbnail provider
// reads Input and writes one PNG into the existing Output slot.
type ThumbnailRequest struct {
	Inputs    []StagedThumbnailInput `json:"inputs,omitempty"`
	Input     string                 `json:"input"`
	Output    string                 `json:"output"`
	Type      string                 `json:"type"`
	Format    string                 `json:"format"`
	Bounds    int                    `json:"bounds"`
	MaxPixels int64                  `json:"max_pixels"`
}

type ThumbnailResult struct {
	Bytes int64 `json:"bytes"`
}

// ThumbnailPlan is optional. The host snapshots these inputs in order and
// incorporates their roles, bytes and the provider recipe in the cache key.
type ThumbnailPlan struct {
	Recipe       string                `json:"recipe"`
	Dependencies []ThumbnailDependency `json:"dependencies,omitempty"`
}

type ThumbnailDependency struct {
	Role string `json:"role"`
	Path string `json:"path" jsonschema:"relative physical file in the selected asset's mount"`
}

type StagedThumbnailInput struct {
	Role string `json:"role"`
	Path string `json:"path" jsonschema:"absolute host-staged read-only input"`
}
