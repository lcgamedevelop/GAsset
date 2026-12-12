# Application and UI Icons

The packaged application uses [icon.png](../../../src/resources/icon.png). Native controls use the artwork and theme accent assigned to each application role. The artboard renderer embeds the Lucide font and glyph mapping for named icon layers. [Desktop roles](../../../src/app/desktop/icons.go) · [Artboard icons](../../../src/plugins/builtin/artboard/icons.go)

Mind maps, class diagrams, and UI Preview canvases use their own glyphs in plugin navigation and history. Artboard icon layers accept `document.mindmap`, `document.class`, and `document.artboard`. Files uses registered resource artwork for these formats. [Document artwork](../../../src/framework/rendering/document_icons.go)

## Resource Type Icons

The Files framework supplies the file and folder icons. Plugins contribute their own file artwork by provider and resource type ID. Each built-in type has distinct color artwork. Extensions that share a type ID also share its icon. A file with no available contribution uses the file icon. Details, Tree, Columns, Icons, and file information share the lookup. Generated thumbnails take priority where the view displays a content preview. [Bundled artwork](../../../src/framework/plugins/resource-icons) · [Package contract](plugin-boundaries.md#resource-type-icons) · [Resource types](resource-types.md)

## Plugin Icons

Settings uses the same plugin glyph and accent in its plugin navigation and installed package list. The expanded sidebar and compact rail use the same lookup. The File Explorer provider and Files entry share the blue file icon. UI Preview uses peach, Class Diagrams uses periwinkle, Mind Maps uses mint, and Git uses coral. Image Thumbnails uses teal, DCC Types uses amber, and Unity Types uses violet. Other packages use an accented package icon. Each accent has a shade for Light and Dark. Custom icon overrides continue to supply their artwork. [Plugin icons](../../../src/app/desktop/plugin_icons.go) · [Artboards](../design/37-compact-sidebar-icon-colors.uipreview) · [Class diagram](../class-diagrams/compact-sidebar-icon-colors.mmd)

## Application Role Colors

Settings navigation, Custom icons, and each control that uses the same role share one default glyph and one accent for each theme. Hover and selection keep the role accent, and labels follow their control's text colors. Disabled controls dim the artwork. A folder can use an open or closed glyph with the same role accent and override. [Role catalog](../../../src/app/desktop/icons.go) · [Icon ownership](../class-diagrams/compact-sidebar-icon-colors.mmd)

## Custom Icons

Open **Settings → Application preferences → Custom icons** to browse role groups, choose a preview image, and restore defaults. The icon store accepts SVG, PNG, or JPEG up to 4 MiB and bitmap dimensions up to 2048 px per side. It keeps imported assets under application state. A replacement keeps the original SVG fills and strokes or bitmap pixels. SVG `currentColor` inherits the role accent. Restoring a role shows its colored default in its preview and live controls. Terminal uses `settings.terminal`, Columns uses `columns`, and Git uses `git`. [Icon store](../../../src/framework/preferences/icons.go) · [Custom icon artboard](../design/11-icon-settings.uipreview)

The workspace MCP grant exposes `gasset.framework.application.icons`. Administration enables `validate_icon` and `set_icon` in the same namespace. Use the role ID with an empty `path` to restore its colored default. [Icon tools](../../../src/framework/automation/icons.go)
