package library

import "fmt"

type SortField string

const (
	SortName     SortField = "name"
	SortType     SortField = "type"
	SortSize     SortField = "size"
	SortModified SortField = "modified"
)

type SortSpec struct {
	Field        SortField `json:"field"`
	Descending   bool      `json:"descending"`
	FoldersFirst bool      `json:"foldersFirst"`
}

func DefaultSort() SortSpec {
	return SortSpec{Field: SortName, FoldersFirst: true}
}

func (s SortSpec) Validate() error {
	switch s.Field {
	case SortName, SortType, SortSize, SortModified:
		return nil
	default:
		return fmt.Errorf("unsupported sort field %q", s.Field)
	}
}

func (s SortSpec) Normalized() SortSpec {
	if s.Field == "" {
		return DefaultSort()
	}
	return s
}
