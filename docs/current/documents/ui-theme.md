# Themes and Palettes

Open **Settings → Application preferences → Appearance and colors**. The **Theme** field offers Light, Dark, and Follow System. The **Color profiles** section selects a palette for each mode. Graphite Light and Graphite Dark are built in. Files, menus, Settings, and plugin controls share palette roles. Media keeps its original pixels. [UI standard](ui-style.md) · [Window theme](window-theme.md) · [Feature map](../mindmaps/overview.mmd)

## Edit a Palette

1. Select a saved **Light palette** or **Dark palette** in Color profiles.
2. Choose **Duplicate and edit** to start a draft. Custom palettes also offer **Edit** and **Delete**. Set the name, shared hue and saturation, and the 15 role lightness values. The sample updates with the draft and moves below the form in a narrow window.
3. Choose **Save and use** to save and select the palette. Contrast errors identify the affected roles and required ratio. A save failure keeps the draft. When another client saves a newer revision, **Load latest** opens it.
4. Leaving a draft offers **Keep editing** or **Discard changes**. Minimizing keeps the editor. Deleting the selected palette falls back to Graphite for that mode. Restoring the page defaults selects both Graphite palettes and preserves custom palette records.

## Data and Ownership

Go preferences store the selected appearance and the Light and Dark palette profiles. The palette renderer derives semantic colors for MyGo controls, source viewers, and artboards. Draft edits stay in the editor until saved. [Palette definitions](../../../src/framework/preferences/builtin-palettes.json) · [Go theme](../../../src/app/desktop/theme.go)

UI Preview uses the selected palette for layers that name a color role. The same choices apply to covers and PNG exports. [UI Preview](plugins/ui-preview.md)

## MCP Operations

The local desktop grant publishes `gasset.framework.theme.list`, `gasset.framework.theme.palette`, `gasset.framework.theme.preview`, and `gasset.framework.view.theme_palette`. Grants with application administration also expose `theme.select`, `theme.save`, and `theme.remove`. Use the latest revision from `list` for writes. The editor and MCP share the color validation and persistence path.

## Acceptance

Preview, save, switch, and restart with a custom palette per mode. Change OS theme in Follow System. Review lists, Settings, plugins, window background, selected rows, focus, enlarged text, and narrow windows. Exercise low contrast, stale revision, save failure, delete, and reset. Switch and export a role-based artboard and check geometry, resolved roles, and its 1920 × 1080 PNG.
