package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
)

func (d *Desktop) refreshArtboardPreview(session *library.Session) {
	preview := &d.preview
	if session == nil || preview.session != session || preview.renderer != "uipreview" || d.closing {
		return
	}
	if preview.reloading || preview.loading {
		preview.reloadPending = true
		return
	}
	entry, pane, revision := preview.entry, preview.pane, preview.revision
	root, ok := d.paneRoot(pane, entry.RootID)
	if !ok || d.paneSession(pane) != session || preview.web == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	preview.reloading = true
	body, screen, ready, all := preview.body, preview.screen, preview.ready, !preview.quick
	palette := d.palette(pane.artboardTheme.effectiveDark())
	compiler, page := d.runtime.Documents, preview.web.Page()
	go func() {
		defer end()
		var source documents.Source
		next, err := session.Catalog.Find(session.Context, entry.ID)
		if err == nil && (next.RootID != entry.RootID || next.Relative != entry.Relative) {
			err = errors.New("the UI Preview source moved")
		}
		var snapshot library.SourceSnapshot
		selected := screen
		if err == nil {
			snapshot, err = root.ReadSourceSnapshot(session.Context, entry.Relative, artboard.SourceLimit)
			if err == nil && (!ready || string(snapshot.Body) != body) {
				validation := artboard.Validate(session.Workspace, root.ID, string(snapshot.Body))
				if validation.Valid {
					if !slices.ContainsFunc(validation.Screens, func(candidate artboard.EditScreen) bool { return candidate.ID == screen }) {
						selected = ""
					}
					source, err = prepareArtboardScene(session.Context, compiler, session, root, string(snapshot.Body), selected, palette, all)
				} else {
					problem := validation.Diagnostics[0]
					err = artboard.Diagnostic{Line: problem.Line, Column: problem.Column, Message: problem.Message}
				}
			}
		}
		d.window.Update(func() {
			if preview.revision != revision || d.paneSession(pane) != session || d.closing {
				return
			}
			preview.reloading = false
			if snapshot.Revision != "" {
				preview.entry = next
				preview.body = string(snapshot.Body)
				preview.artboardRevision = snapshot.Revision
			}
			if err != nil {
				preview.diagnostic = err.Error()
				d.finishArtboardPreview(err)
			} else if source.Body != "" {
				source.PreserveViewport = selected == screen && preview.ready
				preview.artboardLastValid, preview.artboardPalette = preview.body, source.Palette
				preview.screen, preview.screens = selected, source.Screens
				if !all && selected == "" && len(source.Screens) != 0 {
					preview.screen = source.Screens[0].ID
				}
				preview.loading, preview.diagnostic = true, ""
				preview.revision = rand.Text()
				d.presentPreview(page, source, preview.revision)
			} else if preview.diagnostic == "" {
				d.finishArtboardPreview(nil)
			}
			if preview.reloadPending && !preview.loading {
				preview.reloadPending = false
				d.refreshArtboardPreview(session)
			}
			if !preview.loading && !preview.reloading {
				d.refreshActiveArtboardTheme()
			}
		})
	}()
}

func prepareArtboardScene(ctx context.Context, compiler documents.Compilers, session *library.Session, root library.Root,
	body, screen string, palette preferences.Palette, all bool) (documents.Source, error) {
	source, _, err := compiler.Prepare(ctx, "uipreview", []byte(body), session.Workspace, root,
		documents.CompileOptions{Palette: palette, Screen: screen, AllScreens: all})
	return source, err
}

func (d *Desktop) finishArtboardPreview(err error) {
	preview := &d.preview
	open := preview.artboardReady
	preview.artboardReady = nil
	if err == nil {
		preview.artboardProblem = nil
	} else if !errors.Is(err, context.Canceled) {
		var diagnostic artboard.Diagnostic
		if errors.As(err, &diagnostic) {
			preview.artboardProblem = &artboard.SourceProblem{Line: max(1, diagnostic.Line), Column: max(1, diagnostic.Column), Message: diagnostic.Message}
		} else {
			preview.artboardProblem = &artboard.SourceProblem{Line: 1, Column: 1, Message: err.Error()}
		}
	}
	if open != nil {
		open(err)
	}
}
