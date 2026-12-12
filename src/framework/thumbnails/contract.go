package thumbnails

import "github.com/lcgamedevelop/GAsset/src/sdk"

type ToolRequest struct {
	ID                   int64  `json:"id,omitempty"`
	Bounds               int    `json:"bounds,omitempty" jsonschema:"delivery bound in pixels, 128 or 256"`
	Revision             string `json:"revision,omitempty" jsonschema:"asset revision from the current browse result, required with async"`
	Async                bool   `json:"async,omitempty" jsonschema:"return a ticket and poll for a completed preview"`
	Ticket               string `json:"ticket,omitempty" jsonschema:"poll or release an existing scoped request"`
	Release              bool   `json:"release,omitempty" jsonschema:"release the supplied ticket and its byte lease"`
	Visible              bool   `json:"visible,omitempty" jsonschema:"apply the viewport demand delay before generating on a miss"`
	KnownPreviewRevision string `json:"known_preview_revision,omitempty" jsonschema:"validate previously downloaded bytes before use"`
}

type ToolResult struct {
	Key             string          `json:"key,omitempty"`
	Bytes           int             `json:"bytes,omitempty"`
	State           string          `json:"state,omitempty"`
	Phase           Phase           `json:"phase,omitempty"`
	Ticket          string          `json:"ticket,omitempty"`
	PreviewRevision string          `json:"preview_revision,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Info            *sdk.Inspection `json:"info,omitempty"`
}

type ChunkRequest struct {
	Key    string `json:"key"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit" jsonschema:"maximum raw bytes, from 1 to 65536"`
}

type ChunkResult struct {
	Data string `json:"data" jsonschema:"base64 encoded PNG bytes"`
	End  bool   `json:"end"`
}
