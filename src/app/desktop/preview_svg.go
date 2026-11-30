package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type previewSVGInput struct {
	Path            string `json:"path,omitempty" jsonschema:"absolute SVG path in the granted workspace, or omit to show the desktop save dialog"`
	ReplaceExisting bool   `json:"replace_existing,omitempty" jsonschema:"replace an existing file when an explicit path is provided"`
}

type previewSVGResult struct {
	Path   string  `json:"path"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type previewSVGJob struct {
	cancel context.CancelFunc
	owner  sdk.OwnerRef
}

func (input previewSVGInput) validate(writes bool) error {
	if input.Path != "" && !writes {
		return errors.New("an explicit SVG path requires a writable local grant")
	}
	if input.Path != "" && !isSVGPath(input.Path) {
		return errors.New("expected an absolute SVG path")
	}
	return nil
}

func isSVGPath(path string) bool {
	return len(path) <= 16384 && !strings.ContainsRune(path, 0) && filepath.IsAbs(path) &&
		strings.EqualFold(filepath.Ext(path), ".svg")
}

func (d *Desktop) previewExportBusy() bool {
	return d.preview.choosingOutput || d.preview.preparingPNG || d.preview.pngJob != nil || d.preview.svgJob != nil
}

func (d *Desktop) exportSVG() {
	preview := &d.preview
	scene, ready := preview.bridge.Snapshot()
	session, revision, owner := preview.session, preview.revision, preview.owner
	if !ready || session == nil || d.previewExportBusy() {
		return
	}
	current := func() bool {
		return preview.session == session && preview.revision == revision && preview.owner == owner
	}
	d.savePreparedSVG(session.Context, session, scene, previewSVGInput{}, current, d.reportSVGAdmission)
}

func (d *Desktop) reportSVGAdmission(_ previewSVGResult, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		d.report(err)
	}
}

func (d *Desktop) savePreparedSVG(ctx context.Context, session *library.Session, scene documents.Scene,
	input previewSVGInput, current func() bool, complete func(previewSVGResult, error)) {
	owner := d.preview.owner
	save := func(path string, err error) {
		if err == nil {
			err = errors.Join(ctx.Err(), session.Context.Err())
		}
		if err == nil && input.Path == "" && filepath.Ext(path) == "" {
			path += ".svg"
		}
		if err == nil && !isSVGPath(path) {
			err = errors.New("expected an absolute SVG path")
		}
		if err == nil && (d.closing || !current() || d.previewExportBusy()) {
			err = errors.New("the SVG export view is no longer available")
		}
		if err == nil {
			err = d.writePreviewSVG(ctx, session, owner, scene, path, input, complete)
		}
		if err != nil {
			complete(previewSVGResult{}, err)
		}
	}
	if input.Path == "" {
		d.chooseExport(session, "SVG", "SVG document", "", save)
		return
	}
	save(input.Path, nil)
}

func (d *Desktop) writePreviewSVG(ctx context.Context, session *library.Session, owner sdk.OwnerRef,
	scene documents.Scene, path string, input previewSVGInput, complete func(previewSVGResult, error)) error {
	end, err := session.BeginWork()
	if err != nil {
		return err
	}
	writeContext, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.Context, cancel)
	job := &previewSVGJob{owner: owner, cancel: cancel}
	d.preview.svgJob = job
	live := session.StartTask(writeContext, tasks.Spec{
		Kind: "export.svg", Target: filepath.Base(path), Phase: "writing",
	}, cancel)
	go func() {
		defer end()
		defer live.Finish()
		defer cancel()
		defer stop()
		err := context.Canceled
		if d.previewSVGOwnerAvailable(owner) {
			err = publishPreviewSVG(writeContext, session, scene.SVG, path, input)
		}
		d.window.Update(func() {
			if d.preview.svgJob == job {
				d.preview.svgJob = nil
			}
			var result previewSVGResult
			if err == nil {
				result = previewSVGResult{Path: path, Width: scene.Width, Height: scene.Height}
				d.status = "Saved " + filepath.Base(path)
			}
			complete(result, err)
		})
	}()
	return nil
}

func (d *Desktop) previewSVGOwnerAvailable(owner sdk.OwnerRef) bool {
	provider, available := d.providers.Find(owner.ProviderID)
	return available && provider.Generation == owner.Generation && d.providers.ScopeAvailable(owner.Scope)
}

func publishPreviewSVG(ctx context.Context, session *library.Session, svg, path string, input previewSVGInput) error {
	write := func(file *os.File) error {
		_, err := file.WriteString(svg)
		return err
	}
	if input.Path == "" {
		return library.ReplaceFileContext(ctx, path, write)
	}
	return session.WriteMountedFileContext(ctx, path, input.ReplaceExisting, write)
}
