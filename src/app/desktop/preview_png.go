package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type previewPNGInput struct {
	Path            string `json:"path,omitempty" jsonschema:"absolute PNG path in the granted workspace, or omit to show the desktop save dialog"`
	ReplaceExisting bool   `json:"replace_existing,omitempty" jsonschema:"replace an existing file when an explicit path is provided"`
}

type previewPNGResult struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (input previewPNGInput) validate(writes bool) error {
	if input.Path == "" {
		return nil
	}
	if !writes {
		return errors.New("an explicit PNG path requires a writable local grant")
	}
	if !isPNGPath(input.Path) {
		return errors.New("expected an absolute PNG path")
	}
	return nil
}

func isPNGPath(path string) bool {
	return len(path) <= 16384 && !strings.ContainsRune(path, 0) && filepath.IsAbs(path) &&
		strings.EqualFold(filepath.Ext(path), ".png")
}

func (d *Desktop) savePreparedPNG(ctx context.Context, session *library.Session, scene documents.Scene, name string,
	width, height int, input previewPNGInput, available func() bool, complete func(previewPNGResult, error)) {
	save := func(path string, err error) {
		if err == nil && input.Path == "" && filepath.Ext(path) == "" {
			path += ".png"
		}
		if err == nil && !isPNGPath(path) {
			err = errors.New("expected an absolute PNG path")
		}
		if err == nil && !available() {
			err = errors.New("the export view is no longer available")
		}
		if err == nil {
			target := pngTarget{path: path, width: width, height: height, replace: input.Path == "" || input.ReplaceExisting}
			if input.Path != "" {
				target.scope = session
			}
			err = d.startPNG(ctx, session, scene, target, func(err error) {
				if err != nil {
					complete(previewPNGResult{}, err)
				} else {
					complete(previewPNGResult{Path: path, Width: width, Height: height}, nil)
				}
			})
		}
		if err != nil {
			complete(previewPNGResult{}, err)
		}
	}
	if input.Path == "" {
		d.chooseExport(session, "PNG", "PNG image", name, save)
	} else {
		save(input.Path, nil)
	}
}
