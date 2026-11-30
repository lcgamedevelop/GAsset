package library

import (
	"errors"
	"slices"
	"time"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var ErrViewRevision = errors.New("stale_view")
var ErrPastePreview = errors.New("stale_preview")

type FileViewLocation struct {
	RootID    string `json:"root_id"`
	Directory string `json:"directory"`
}

type FileViewFilters struct {
	Search     string    `json:"search,omitempty"`
	Types      []string  `json:"types,omitempty"`
	Extensions []string  `json:"extensions,omitempty"`
	Sort       *SortSpec `json:"sort,omitempty"`
	Hidden     bool      `json:"hidden,omitempty"`
}

type FileViewAssetRef struct {
	ID       int64  `json:"asset_id,omitempty"`
	Revision string `json:"revision,omitempty"`
}

type FileViewAsset struct {
	FileViewAssetRef
	RootID    string   `json:"root_id"`
	Path      string   `json:"path"`
	Name      string   `json:"name"`
	Directory bool     `json:"directory"`
	Type      FileType `json:"type"`
	Size      int64    `json:"size"`
}

// FileViewState is a logical Files pane owned by one workspace grant.
type FileViewState struct {
	Location     *FileViewLocation  `json:"location,omitempty"`
	Filters      FileViewFilters    `json:"filters"`
	Selection    *FileViewAsset     `json:"selection,omitempty"`
	Preview      *FileViewAsset     `json:"preview,omitempty"`
	History      []FileViewLocation `json:"history,omitempty"`
	HistoryIndex int                `json:"history_index"`
}

func (f FileViewState) clone() FileViewState {
	f.History = slices.Clone(f.History)
	f.Filters.Types = slices.Clone(f.Filters.Types)
	f.Filters.Extensions = slices.Clone(f.Filters.Extensions)
	if f.Filters.Sort != nil {
		value := *f.Filters.Sort
		f.Filters.Sort = &value
	}
	if f.Location != nil {
		value := *f.Location
		f.Location = &value
	}
	if f.Selection != nil {
		value := *f.Selection
		f.Selection = &value
	}
	if f.Preview != nil {
		value := *f.Preview
		f.Preview = &value
	}
	return f
}

func (v *ViewSessions) SaveFiles(id string, revision uint64, files FileViewState) (LogicalView, error) {
	return v.change(id, func(entry *logicalViewEntry) error {
		if entry.Revision != revision {
			return ErrViewRevision
		}
		files = files.clone()
		entry.Files = &files
		entry.Revision++
		return nil
	})
}

type FileViewClipboard struct {
	Asset  FileViewAsset
	Action Action
	Source ImportSource
	Owner  sdk.OwnerRef
	stamp  uint64
}

type FileViewPaste struct {
	ID             string
	Owner          sdk.OwnerRef
	Expires        time.Time
	Review         PasteReview
	FromClipboard  bool
	clipboardStamp uint64
}

func (v *ViewSessions) ReadFileClipboard(id string) (LogicalView, *FileViewClipboard, error) {
	var clipboard *FileViewClipboard
	view, err := v.change(id, func(entry *logicalViewEntry) error {
		if entry.clipboard != nil {
			value := *entry.clipboard
			clipboard = &value
		}
		return nil
	})
	return view, clipboard, err
}

func (v *ViewSessions) SetFileClipboard(id string, revision uint64, value *FileViewClipboard) (LogicalView, error) {
	return v.change(id, func(entry *logicalViewEntry) error {
		if entry.Revision != revision {
			return ErrViewRevision
		}
		entry.Revision++
		entry.clipboard, entry.paste = nil, nil
		if value != nil {
			clipboard := *value
			clipboard.stamp = entry.Revision
			entry.clipboard = &clipboard
		}
		return nil
	})
}

func (v *ViewSessions) SaveFilePaste(id string, revision uint64, draft FileViewPaste) error {
	_, err := v.change(id, func(entry *logicalViewEntry) error {
		if entry.Revision != revision {
			return ErrViewRevision
		}
		if draft.FromClipboard {
			if entry.clipboard == nil || entry.clipboard.Owner != draft.Owner {
				return ErrPastePreview
			}
			draft.clipboardStamp = entry.clipboard.stamp
		}
		entry.paste = &draft
		entry.Revision++
		return nil
	})
	return err
}

// TakeFilePaste consumes the current review so it can admit at most one write.
func (v *ViewSessions) TakeFilePaste(id, preview string, owner sdk.OwnerRef, check func(PasteReview) error) (FileViewPaste, error) {
	var draft FileViewPaste
	_, err := v.change(id, func(entry *logicalViewEntry) error {
		if entry.paste == nil || entry.paste.ID != preview || entry.paste.Owner != owner ||
			!time.Now().Before(entry.paste.Expires) {
			return ErrPastePreview
		}
		if check != nil {
			if err := check(entry.paste.Review); err != nil {
				return err
			}
		}
		draft = *entry.paste
		entry.paste = nil
		entry.Revision++
		return nil
	})
	return draft, err
}

func (v *ViewSessions) FinishFilePaste(id string, draft FileViewPaste) {
	if !draft.FromClipboard || draft.Review.Action() != Move {
		return
	}
	_, _ = v.change(id, func(entry *logicalViewEntry) error {
		if entry.clipboard != nil && entry.clipboard.stamp == draft.clipboardStamp {
			entry.clipboard = nil
			if entry.paste != nil && entry.paste.clipboardStamp == draft.clipboardStamp {
				entry.paste = nil
			}
			entry.Revision++
		}
		return nil
	})
}
