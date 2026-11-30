package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
)

type artboardThemeMode string

const (
	artboardThemeActive artboardThemeMode = "active"
	artboardThemeLight  artboardThemeMode = "light"
	artboardThemeDark   artboardThemeMode = "dark"
)

var artboardThemeChoices = [...]artboardThemeMode{artboardThemeActive, artboardThemeLight, artboardThemeDark}

func (mode artboardThemeMode) current() artboardThemeMode {
	if mode == "" {
		return artboardThemeActive
	}
	return mode
}

func (mode artboardThemeMode) valid() bool {
	return mode == artboardThemeActive || mode == artboardThemeLight || mode == artboardThemeDark
}

func (mode artboardThemeMode) effectiveDark() bool {
	return mode == artboardThemeDark || (mode.current() == artboardThemeActive && mygo.Theme.IsDark())
}

type artboardThemeInput struct {
	ThemeMode *artboardThemeMode `json:"theme_mode,omitempty" jsonschema:"active, light or dark"`
	Event     string             `json:"event,omitempty"`
	Value     string             `json:"value,omitempty" jsonschema:"native selector index; 0 for active, 1 for light, 2 for dark"`
}

func (input artboardThemeInput) selectedMode() (artboardThemeMode, error) {
	if input.ThemeMode != nil {
		if input.ThemeMode.valid() {
			return *input.ThemeMode, nil
		}
	} else if index, err := strconv.Atoi(input.Value); err == nil && index >= 0 && index < len(artboardThemeChoices) {
		return artboardThemeChoices[index], nil
	}
	return "", errors.New("expected an artboard theme mode of active, light or dark")
}

func (d *Desktop) artboardPaletteMenu(c *ui.Context) {
	preview := &d.preview
	if preview.pane == nil || preview.session == nil || preview.artboardPalette == nil {
		return
	}
	mode := preview.pane.artboardTheme.current()
	label := func(mode artboardThemeMode) string {
		return surfaceLabel(c.Locale(), artboardToolPrefix+"theme_"+string(mode))
	}
	ui.MenuButton(c.Key("artboard-theme"), label(mode), func(menu *ui.Menu) {
		for _, choice := range artboardThemeChoices {
			if menu.Item(label(choice)).ID(string(choice)).Checked(mode == choice).Chosen() {
				d.changeArtboardTheme(preview.session.Context, preview.pane, choice, func(err error) {
					if err != nil && !errors.Is(err, context.Canceled) {
						d.report(err)
					}
				})
			}
		}
	}).Width(120).MinWidth(70).Disabled(preview.loading || preview.reloading)
}

// changeArtboardTheme is also used by the native menu and by effective app appearance updates.
func (d *Desktop) changeArtboardTheme(ctx context.Context, pane *browser, mode artboardThemeMode, complete func(error)) {
	if err := ctx.Err(); err != nil {
		complete(err)
		return
	}
	preview := &d.preview
	session, owner, revision := d.paneSession(pane), preview.owner, preview.revision
	if session == nil || d.closing {
		complete(errInactiveArtboardView)
		return
	}
	if preview.pane != pane || preview.renderer != "uipreview" || !preview.full || preview.artboardPalette == nil {
		pane.artboardTheme = mode
		complete(nil)
		return
	}
	if preview.loading || preview.reloading {
		complete(errors.New("the UI Preview canvas is not ready"))
		return
	}
	palette := d.palette(mode.effectiveDark())
	if *preview.artboardPalette == documents.IdentifyPalette(palette) {
		pane.artboardTheme = mode
		complete(nil)
		return
	}
	root, ok := d.paneRoot(pane, preview.entry.RootID)
	if !ok || preview.web == nil {
		complete(errInactiveArtboardView)
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		complete(err)
		return
	}
	preview.reloading = true
	body, screen := preview.artboardLastValid, preview.screen
	compiler, page := d.runtime.Documents, preview.web.Page()
	go func() {
		defer end()
		prepare, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(session.Context, cancel)
		defer stop()
		source, err := prepareArtboardScene(prepare, compiler, session, root, body, screen, palette, true)
		d.window.Update(func() {
			if preview.revision != revision || d.closing {
				complete(context.Canceled)
				return
			}
			preview.reloading = false
			if err == nil && !d.activeArtboardView(session, owner.ProviderID, owner.Generation) {
				err = errInactiveArtboardView
			}
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				complete(err)
				d.finishPendingPreviewReload()
				return
			}
			previousMode, previousPalette := pane.artboardTheme, preview.artboardPalette
			previousDiagnostic, previousProblem := preview.diagnostic, preview.artboardProblem
			pane.artboardTheme = mode
			preview.artboardPalette = source.Palette
			preview.artboardReady = func(err error) {
				if err == nil {
					preview.diagnostic, preview.artboardProblem = previousDiagnostic, previousProblem
				} else {
					pane.artboardTheme, preview.artboardPalette = previousMode, previousPalette
				}
				complete(err)
			}
			source.PreserveViewport = preview.ready
			preview.loading = true
			preview.revision = rand.Text()
			d.presentPreview(page, source, preview.revision)
		})
	}()
}

func (d *Desktop) refreshActiveArtboardTheme() {
	preview := &d.preview
	pane, session := preview.pane, preview.session
	if pane == nil || session == nil || !d.activeArtboardView(session, preview.owner.ProviderID, preview.owner.Generation) {
		return
	}
	d.refreshArtboardChrome()
	mode := pane.artboardTheme.current()
	if preview.loading || preview.reloading {
		preview.reloadPending = true
		return
	}
	if preview.artboardPalette != nil && *preview.artboardPalette != documents.IdentifyPalette(d.palette(mode.effectiveDark())) {
		d.changeArtboardTheme(session.Context, pane, mode, func(err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				d.report(err)
			}
		})
	}
}
