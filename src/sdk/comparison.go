package sdk

const ComparisonCapability = "compare"

// ComparisonSnapshot describes a captured resource version. Paths are logical
// names within the snapshot's source, and revision and object are opaque IDs.
type ComparisonSnapshot struct {
	Path     string `json:"path"`
	Revision string `json:"revision,omitempty"`
	Object   string `json:"object,omitempty"`
	TypeID   string `json:"type_id,omitempty"`
	Size     int64  `json:"size"`
	State    string `json:"state"`
}

type ComparisonRequest struct {
	Before ComparisonSnapshot `json:"before"`
	After  ComparisonSnapshot `json:"after"`
}

// ComparisonPresentation names the bundled renderer the owning provider uses
// for the pair. The host supplies each side's content and asset authority.
type ComparisonPresentation struct {
	Renderer string `json:"renderer"`
}

type ComparisonSide struct {
	ComparisonSnapshot
	Diagnostic   string `json:"diagnostic,omitempty"`
	PreviewBytes int    `json:"preview_bytes,omitempty"`
}

type ComparisonResult struct {
	Difference
	BeforeSide         ComparisonSide `json:"before_side"`
	AfterSide          ComparisonSide `json:"after_side"`
	Visual             bool           `json:"visual"`
	Text               bool           `json:"text"`
	PreviewID          string         `json:"preview_id,omitempty"`
	Diagnostic         string         `json:"diagnostic,omitempty"`
	ProviderID         string         `json:"provider_id,omitempty"`
	ProviderGeneration string         `json:"provider_generation,omitempty"`
}
