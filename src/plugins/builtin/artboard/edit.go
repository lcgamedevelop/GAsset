package artboard

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const sourceExtension = ".uipreview"

type EditScreen struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type SourceProblem struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

type Validation struct {
	Valid       bool            `json:"valid"`
	Screens     []EditScreen    `json:"screens"`
	Diagnostics []SourceProblem `json:"diagnostics"`
}

type EditSource struct {
	ResourceID   string `json:"resource_id"`
	RootID       string `json:"root_id"`
	Path         string `json:"path"`
	Contents     string `json:"contents"`
	FileRevision string `json:"file_revision"`
	Validation
}

type ReplaceResult struct {
	ResourceID   string            `json:"resource_id"`
	FileRevision string            `json:"file_revision"`
	OperationID  library.UndoToken `json:"operation_id,omitempty"`
	UndoToken    library.UndoToken `json:"undo_token,omitempty"`
}

type LayoutExport struct {
	Version      int    `json:"version"`
	ResourceID   string `json:"resource_id"`
	RootID       string `json:"root_id"`
	Path         string `json:"path"`
	FileRevision string `json:"file_revision"`
	Canvas       Canvas `json:"canvas"`
}

// Validate checks the original source grammar and explicit asset mount IDs.
// Missing assets remain valid and appear as placeholders during rendering.
func Validate(workspace library.Workspace, rootID, text string) Validation {
	result := Validation{Screens: []EditScreen{}, Diagnostics: []SourceProblem{}}
	mounts := make(map[string]bool, len(workspace.Roots))
	for _, mount := range workspace.Roots {
		mounts[mount.ID] = true
	}
	if !mounts[rootID] {
		result.Diagnostics = append(result.Diagnostics, SourceProblem{Line: 1, Column: 1, Message: "canvas root is outside the workspace"})
		return result
	}
	canvas, err := Parse(strings.NewReader(text))
	if err != nil {
		var problem Diagnostic
		if errors.As(err, &problem) {
			result.Diagnostics = append(result.Diagnostics, SourceProblem{Line: max(problem.Line, 1), Column: problem.Column, Message: problem.Message})
		} else {
			result.Diagnostics = append(result.Diagnostics, SourceProblem{Line: 1, Column: 1, Message: err.Error()})
		}
		return result
	}
	for _, screen := range canvas.Screens {
		result.Screens = append(result.Screens, EditScreen{ID: screen.ID, Name: screen.Name, Width: screen.Width, Height: screen.Height})
		for _, layer := range screen.Layers {
			if layer.Asset.Root != "" && !mounts[layer.Asset.Root] {
				result.Diagnostics = append(result.Diagnostics, SourceProblem{Line: layer.line, Column: 1,
					Message: "asset root is outside the workspace: " + layer.Asset.Root})
				if len(result.Diagnostics) == 32 {
					return result
				}
			}
		}
	}
	result.Valid = len(result.Diagnostics) == 0
	return result
}

func ReadEditSource(ctx context.Context, session *library.Session, id int64) (EditSource, error) {
	entry, root, err := editTarget(ctx, session, id)
	if err != nil {
		return EditSource{}, err
	}
	snapshot, err := root.ReadSourceSnapshot(ctx, entry.Relative, SourceLimit)
	if err != nil {
		return EditSource{}, err
	}
	text := string(snapshot.Body)
	return EditSource{ResourceID: strconv.FormatInt(entry.ID, 10), RootID: root.ID, Path: entry.Relative, Contents: text,
		FileRevision: snapshot.Revision, Validation: Validate(session.Workspace, root.ID, text)}, nil
}

// ExportLayout reads the same indexed revision as source editing and returns references to the original assets.
func ExportLayout(ctx context.Context, session *library.Session, id int64) (LayoutExport, error) {
	source, err := ReadEditSource(ctx, session, id)
	if err != nil {
		return LayoutExport{}, err
	}
	if !source.Valid {
		problem := source.Diagnostics[0]
		return LayoutExport{}, Diagnostic{Line: problem.Line, Column: problem.Column, Message: problem.Message}
	}
	canvas, err := Parse(strings.NewReader(source.Contents))
	if err != nil {
		return LayoutExport{}, err
	}
	if len(canvas.Screens) == 0 {
		return LayoutExport{}, errors.New("the UI Preview canvas has no screens")
	}
	for i := range canvas.Screens {
		if canvas.Screens[i].Layers == nil {
			canvas.Screens[i].Layers = []Layer{}
		}
	}
	return LayoutExport{Version: 1, ResourceID: source.ResourceID, RootID: source.RootID, Path: source.Path,
		FileRevision: source.FileRevision, Canvas: canvas}, ctx.Err()
}

func ReplaceEditSource(ctx context.Context, session *library.Session, files *library.Files,
	id int64, revision, text, requestKey string) (ReplaceResult, error) {
	snapshot, err := files.ReplaceIndexedWorkspaceSource(ctx, session, id, revision, []byte(text), SourceLimit, requestKey,
		func(root library.Root, relative string) error {
			if !strings.EqualFold(filepath.Ext(relative), sourceExtension) {
				return errors.New("expected an indexed .uipreview file")
			}
			if validation := Validate(session.Workspace, root.ID, text); !validation.Valid {
				first := validation.Diagnostics[0]
				return Diagnostic{Line: first.Line, Column: first.Column, Message: first.Message}
			}
			return nil
		})
	if err != nil && snapshot.Receipt == nil {
		return ReplaceResult{}, err
	}
	session.Refresh()
	result := ReplaceResult{ResourceID: strconv.FormatInt(id, 10), FileRevision: snapshot.Revision}
	if snapshot.Receipt != nil {
		result.OperationID = snapshot.Receipt.OperationID
		result.UndoToken = snapshot.Receipt.UndoToken
	}
	return result, err
}

func editTarget(ctx context.Context, session *library.Session, id int64) (library.Entry, library.Root, error) {
	if err := session.Context.Err(); err != nil {
		return library.Entry{}, library.Root{}, err
	}
	entry, err := session.Catalog.Find(ctx, id)
	if err != nil {
		return library.Entry{}, library.Root{}, err
	}
	if entry.Directory || !strings.EqualFold(filepath.Ext(entry.Relative), sourceExtension) {
		return library.Entry{}, library.Root{}, errors.New("expected an indexed .uipreview file")
	}
	for _, root := range session.Workspace.Roots {
		if root.ID == entry.RootID {
			return entry, root, nil
		}
	}
	return library.Entry{}, library.Root{}, errors.New("canvas root is outside the workspace")
}
