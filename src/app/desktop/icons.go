package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
)

var (
	folderIcon           = outlineIcon(`<path d="M3 7a2 2 0 0 1 2-2h4l3 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	fileIcon             = outlineIcon(`<path d="M6 3h8l5 5v12H6zM14 3v6h5"/>`)
	imageIcon            = outlineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m3 17 5-5 4 4 3-3 6 6"/>`)
	diagramIcon          = outlineIcon(`<rect x="9" y="3" width="6" height="5" rx="1"/><path d="M12 8v4m-6 4v-4h12v4"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/>`)
	classDiagramIcon     = outlineIcon(`<path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10"/>`)
	mindMapIcon          = outlineIcon(rendering.DocumentIcon(rendering.DocumentMindMap))
	classDocumentIcon    = outlineIcon(rendering.DocumentIcon(rendering.DocumentClass))
	artboardDocumentIcon = outlineIcon(rendering.DocumentIcon(rendering.DocumentArtboard))
	gitBranchIcon        = outlineIcon(`<circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="6" r="2.5"/><path d="M6 15.5V4m0 9h2a7 7 0 0 0 7-7"/>`)
	settingsIcon         = outlineIcon(`<path d="M9 3h6l.6 2.8 2.2 1.3 2.7-.9 3 5.2-2.1 1.9v2.4l2.1 1.9-3 5.2-2.7-.9-2.2 1.3-.6 2.8H9l-.6-2.8-2.2-1.3-2.7.9-3-5.2 2.1-1.9v-2.4L.5 9.4l3-5.2 2.7.9 2.2-1.3z" transform="translate(2 0) scale(.83)"/><circle cx="12" cy="11.5" r="3"/>`)
	hiddenIcon           = outlineIcon(`<path d="m3 3 18 18M2 12q10-14 20 0l-4 4M2 12l4 4m4 2h4"/>`)
	linkIcon             = outlineIcon(`<path d="m10 14 4-4m-6 6-2 2a3 3 0 0 1-4-4l4-4a3 3 0 0 1 4 0m6 4 4-4a3 3 0 0 0-4-4l-2 2"/>`)
)

func outlineIcon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` + paths + `</svg>`))
}

type iconAccent struct {
	light uint32
	dark  uint32
}

func (accent iconAccent) ink(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return paletteColor(accent.dark)
	}
	return paletteColor(accent.light)
}

var (
	blueIconAccent       = iconAccent{0x225e85, 0x8fc4eb}
	violetIconAccent     = iconAccent{0x574187, 0xbdadf2}
	tealIconAccent       = iconAccent{0x275f72, 0x87ced8}
	amberIconAccent      = iconAccent{0x79521a, 0xe6b76b}
	coralIconAccent      = iconAccent{0xa84631, 0xef9b87}
	mintIconAccent       = iconAccent{0x216959, 0x83cfb8}
	periwinkleIconAccent = iconAccent{0x355c98, 0x9abcf2}
	peachIconAccent      = iconAccent{0x925331, 0xe7aa82}
)

type applicationIconStyle struct {
	glyph  *ui.SVG
	accent iconAccent
}

var applicationIconStyles = map[string]applicationIconStyle{
	"folder":                 {folderIcon, amberIconAccent},
	"file":                   {fileIcon, blueIconAccent},
	"image":                  {imageIcon, tealIconAccent},
	"box":                    {classDiagramIcon, amberIconAccent},
	"git":                    {gitBranchIcon, coralIconAccent},
	"document.mindmap":       {mindMapIcon, mintIconAccent},
	"document.class":         {classDocumentIcon, periwinkleIconAccent},
	"document.artboard":      {artboardDocumentIcon, peachIconAccent},
	"audio":                  {outlineIcon(`<path d="M10 18V6l10-2v12"/><ellipse cx="7" cy="18" rx="3" ry="2"/><ellipse cx="17" cy="16" rx="3" ry="2"/>`), coralIconAccent},
	"animation":              {outlineIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m10 8 6 4-6 4z"/>`), violetIconAccent},
	"settings":               {settingsIcon, violetIconAccent},
	"settings.general":       {settingsGeneralIcon, blueIconAccent},
	"settings.localization":  {settingsLanguageIcon, mintIconAccent},
	"settings.appearance":    {settingsAppearanceIcon, violetIconAccent},
	"settings.shortcuts":     {settingsShortcutIcon, amberIconAccent},
	"settings.files":         {folderIcon, amberIconAccent},
	"settings.ignored":       {hiddenIcon, coralIconAccent},
	"settings.workspaces":    {workspaceSettingsIcon, periwinkleIconAccent},
	"settings.preview":       {artboardDocumentIcon, peachIconAccent},
	"settings.tasks":         {settingsTasksIcon, mintIconAccent},
	"settings.remote_host":   {outlineIcon(`<rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M7 6.5h.5M7 17.5h.5"/>`), blueIconAccent},
	"settings.remote_client": {linkIcon, tealIconAccent},
	"settings.automation":    {outlineIcon(`<path d="m13 2-9 12h7l-1 8 10-12h-7z"/>`), amberIconAccent},
	"settings.plugins":       {classDiagramIcon, violetIconAccent},
	"settings.cache":         {cacheSettingsIcon, peachIconAccent},
	"settings.terminal":      {terminalIcon, mintIconAccent},
	"back":                   {explorerBackIcon, blueIconAccent},
	"forward":                {explorerForwardIcon, blueIconAccent},
	"up":                     {explorerUpIcon, blueIconAccent},
	"refresh":                {settingsReloadIcon, tealIconAccent},
	"search":                 {explorerSearchIcon, blueIconAccent},
	"filter":                 {explorerFilterIcon, violetIconAccent},
	"list":                   {outlineIcon(`<path d="M4 6h2m4 0h10M4 12h2m4 0h10M4 18h2m4 0h10"/>`), periwinkleIconAccent},
	"grid":                   {outlineIcon(`<path d="M4 4h6v6H4zm10 0h6v6h-6zM4 14h6v6H4zm10 0h6v6h-6z"/>`), tealIconAccent},
	"tree":                   {outlineIcon(`<path d="M5 5v15m0-12h6m-6 6h6m-6 6h6m0-15h9m-9 9h9m-9 6h9"/>`), violetIconAccent},
	"columns":                {outlineIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M9 5v14m6-14v14"/>`), blueIconAccent},
	"split":                  {explorerPaneIcon, blueIconAccent},
	"horizontal":             {outlineIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 12h18"/>`), blueIconAccent},
	"expand":                 {outlineIcon(`<path d="M9 3H3v6m12-6h6v6M3 15v6h6m12-6v6h-6"/>`), tealIconAccent},
	"plus":                   {outlineIcon(`<path d="M12 4v16M4 12h16"/>`), mintIconAccent},
	"close":                  {settingsCloseIcon, periwinkleIconAccent},
	"more":                   {outlineIcon(`<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>`), periwinkleIconAccent},
	"info":                   {explorerInfoIcon, blueIconAccent},
	"edit":                   {outlineIcon(`<path d="m4 16 12-12 4 4L8 20H4zM14 6l4 4"/>`), amberIconAccent},
	"trash":                  {outlineIcon(`<path d="M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7"/>`), coralIconAccent},
	"copy":                   {outlineIcon(`<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/>`), tealIconAccent},
	"move":                   {outlineIcon(`<path d="M12 3v18M3 12h18m-12-6 3-3 3 3m-6 12 3 3 3-3M6 9l-3 3 3 3m12-6 3 3-3 3"/>`), periwinkleIconAccent},
	"link":                   {linkIcon, tealIconAccent},
	"check":                  {outlineIcon(`<path d="m4 12 5 5L20 6"/>`), mintIconAccent},
	"layers":                 {workspaceSettingsIcon, violetIconAccent},
	"pin":                    {outlineIcon(`<path d="m10 3 11 11-5 1-4 4-7-7 4-4zm-1 12-6 6"/>`), amberIconAccent},
	"down":                   {settingsExpandedIcon, periwinkleIconAccent},
	"right":                  {settingsCollapsedIcon, periwinkleIconAccent},
	"visible":                {outlineIcon(`<path d="M2 12q10-14 20 0Q12 26 2 12Z"/><circle cx="12" cy="12" r="3"/>`), tealIconAccent},
	"hidden":                 {hiddenIcon, coralIconAccent},
	"undo":                   {outlineIcon(`<path d="m8 5-5 5 5 5m-5-5h11a5 5 0 0 1 0 10"/>`), blueIconAccent},
	"save":                   {outlineIcon(`<path d="M4 3h13l3 3v15H4zM8 3v6h8V3M8 21v-7h8v7"/>`), mintIconAccent},
}

// The optional variant keeps a state glyph, such as an open folder, in the
// same role and lets its override still take precedence.
func drawApplicationIcon(c *ui.Context, store *preferences.IconStore, role string, variant *ui.SVG, size float32) ui.Element {
	style, known := applicationIconStyles[role]
	if !known {
		return ui.Element{}
	}
	ink := style.accent.ink(c)
	if custom, found := store.Lookup(role); found {
		return drawIconArtwork(c, custom.Artwork, size, ink)
	}
	if variant != nil {
		style.glyph = variant
	}
	return ui.Icon(c, style.glyph).Size(size, size).TextColor(ink).Shrink(0)
}

func drawIconArtwork(c *ui.Context, artwork preferences.IconArtwork, size float32, ink ui.Color) ui.Element {
	if artwork.SVG != nil {
		return ui.Image(c, artwork.SVG).Fit(ui.Contain).Size(size, size).TextColor(ink).Shrink(0)
	}
	return ui.Image(c, artwork.Bitmap).Fit(ui.Contain).Size(size, size).Shrink(0)
}

func (d *Desktop) applicationIcon(c *ui.Context, role string, size float32) ui.Element {
	return drawApplicationIcon(c, d.customIcons(), role, nil, size)
}

func (d *Desktop) drawAssetIcon(c *ui.Context, entry library.Entry, size float32) {
	ink := c.Theme().TextMuted
	if entry.Directory {
		d.applicationIcon(c, "folder", size)
		return
	}
	if d.providers != nil && entry.Type.Provider != "" {
		if artwork, found := d.providers.ResourceIcon(entry.Type.Provider, entry.Type.ID); found {
			drawIconArtwork(c, artwork, size, ink)
			return
		}
	}
	d.applicationIcon(c, "file", size)
}

func isHistoryDocument(entry library.Entry) bool {
	document, supported := documents.HistoryProvider(entry.Type.Provider)
	return supported && !entry.Directory && !entry.Symlink && !entry.Ignored && entry.Type.ID == document.Kind
}

func (d *Desktop) drawDocumentIcon(c *ui.Context, kind string, size float32, unavailable bool) {
	d.applicationIcon(c, "document."+kind, size).Disabled(unavailable).PassThrough()
}
