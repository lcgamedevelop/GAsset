package desktop

import (
	"context"
	"log"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type fileViewSizes struct {
	row, tile int
}

func (state *settingsState) fileSizes() fileViewSizes {
	row, tile := state.values.RowSize, state.values.TileSize
	if pending := state.pendingSizes; pending != nil {
		if pending.row != 0 {
			row = pending.row
		}
		if pending.tile != 0 {
			tile = pending.tile
		}
	}
	if row == 0 {
		row = preferences.DefaultRowSize
	}
	if tile == 0 {
		tile = preferences.DefaultTileSize
	}
	return fileViewSizes{row: row, tile: tile}
}

func (d *Desktop) changeFileViewSize(tile bool, size int) {
	state := &d.pluginUI.settings
	if d.closing || state.err != nil {
		return
	}
	sizes := state.pendingSizes
	if sizes == nil {
		sizes = &fileViewSizes{}
	}
	if tile {
		sizes.tile = min(preferences.MaxTileSize, max(preferences.MinTileSize, size))
	} else {
		sizes.row = min(preferences.MaxRowSize, max(preferences.MinRowSize, size))
	}
	state.pendingSizes = sizes
	d.savePendingFileSizes()
}

func (d *Desktop) savePendingFileSizes() {
	state := &d.pluginUI.settings
	if state.busy || state.pendingSizes == nil || d.closing {
		return
	}
	sizes := state.pendingSizes
	if sizes.row == state.values.RowSize {
		sizes.row = 0
	}
	if sizes.tile == state.values.TileSize {
		sizes.tile = 0
	}
	if sizes.row == 0 && sizes.tile == 0 {
		state.pendingSizes = nil
		return
	}
	d.saveSettings(sizes.patch())
}

func (sizes fileViewSizes) patch() preferences.DesktopPatch {
	var patch preferences.DesktopPatch
	if sizes.row != 0 {
		patch.RowSize = &sizes.row
	}
	if sizes.tile != 0 {
		patch.TileSize = &sizes.tile
	}
	return patch
}

func (state *settingsState) completeFileSizeSave(patch preferences.DesktopPatch) {
	sizes := state.pendingSizes
	if sizes == nil {
		return
	}
	if patch.RowSize != nil && sizes.row == *patch.RowSize {
		sizes.row = 0
	}
	if patch.TileSize != nil && sizes.tile == *patch.TileSize {
		sizes.tile = 0
	}
}

// The window has already stopped accepting edits when this runs. Preserve
// the last slider value if it arrived while an earlier save was in progress.
func (sizes fileViewSizes) saveAtExit(store *preferences.DesktopStore) {
	_, err := store.Configure(context.Background(), sizes.patch())
	if err != nil {
		log.Printf("save file view sizes: %v", err)
	}
}

func (d *Desktop) fileSizeSlider(c *ui.Context, tile bool, label string) (ui.Element, int) {
	sizes := d.pluginUI.settings.fileSizes()
	lo, hi, selected := preferences.MinRowSize, preferences.MaxRowSize, sizes.row
	if tile {
		lo, hi, selected = preferences.MinTileSize, preferences.MaxTileSize, sizes.tile
	}
	value := float64(selected)
	slider := graphiteSlider(c, &value, float64(lo), float64(hi)).Label(label).
		Disabled(d.closing || d.pluginUI.settings.err != nil).
		OnChange(func() { d.changeFileViewSize(tile, int(math.Round(value))) })
	return slider, selected
}

func graphiteSlider(c *ui.Context, value *float64, lo, hi float64) ui.Element {
	colors := paletteColors(c)
	return ui.SliderBase(c, value, lo, hi).Step(1).MinWidth(64).Height(20).PaddingX(8).Draw(func(p *ui.Painter, rect ui.Rect) {
		const inset = 8
		const trackHeight = 4
		fraction := float32(max(0, min(1, (*value-lo)/(hi-lo))))
		track := ui.Rect{
			X: rect.X + inset, Y: rect.Y + (rect.H-trackHeight)/2,
			W: max(0, rect.W-2*inset), H: trackHeight,
		}
		thumb := track.X + track.W*fraction
		p.Fill(track, colors.track, trackHeight/2)
		p.Fill(ui.Rect{X: track.X, Y: track.Y, W: thumb - track.X, H: track.H}, colors.action, trackHeight/2)
		knob := ui.Rect{X: thumb - inset, Y: rect.Y + (rect.H-2*inset)/2, W: 2 * inset, H: 2 * inset}
		p.Shadow(knob, inset, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.25))
		p.Fill(knob, colors.action, inset)
	})
}

func (d *Desktop) appearanceFileSize(c *ui.Context, tile bool) {
	key := "row_size"
	if tile {
		key = "tile_size"
	}
	ui.Row(c).Width(220).MinWidth(142).Gap(8).AlignItems(ui.Center).Children(func() {
		slider, size := d.fileSizeSlider(c.Key(key+"-slider"), tile, settingsLabel(c, "setting."+key))
		slider.Grow(1)
		ui.Textf(c, "%d px", size).Width(48 * settingsScale(c)).Shrink(0).SingleLine().TextColor(c.Theme().TextMuted)
	})
}
