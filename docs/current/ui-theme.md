# Themes and Palettes

**Settings → Appearance** includes Light, Dark, and Follow System. Graphite Light and Graphite Dark are built in. Each mode selects its own palette. Files, drawn menu regions, Settings, and plugin controls share roles. Media keeps original pixels. [UI standard](ui-style.md) · [Window theme](window-theme.md) · [Feature map · Themes and Palettes](mindmaps/overview.mmd)

## Edit a Palette

1. Select a saved palette for Light or Dark. **Interface Theme** controls current mode and system following.
2. **Duplicate and Edit** creates a draft. User palettes also support Edit and Delete. Enter name, shared hue and saturation, and per-role lightness. The sample resolves and shows changes immediately. Narrow windows stack it below the form.
3. **Save and Use** commits and selects. Invalid contrast identifies fields and ratios. Save failure keeps the draft. On revision conflict, Load Latest is available.
4. Leaving Settings, closing, quitting, or resetting with edits prompts Keep Editing or Discard. Minimize keeps the editor. Deleting the selected palette falls back to built-in for that mode. Reset selects both built-ins and preserves custom palettes.

## Data and Ownership

Go preferences store the selected appearance and the Light and Dark palette profiles. The palette renderer derives semantic colors for MyGo controls, source viewers, and artboards. Draft edits stay in the editor until saved. [Palette definitions](../../src/framework/preferences/builtin-palettes.json) · [Go theme](../../src/app/desktop/theme.go)

In **Settings → Appearance → Color profiles**, select a saved **Light palette** or **Dark palette**. **Interface Theme** still controls the current mode. Choosing a profile applies it to the window, Files, Settings, and plugin controls. Resetting Appearance selects Graphite Light and Dark and retains the custom profiles. UI Preview uses the selected profiles for layers that name a color role, with the same choices available for covers and PNG export. [UI Preview](plugins/ui-preview.md)

**Duplicate and edit** opens a draft of the selected profile. A custom profile also offers **Edit** and **Delete**. Set the display name, shared hue and saturation, and the 15 role lightness values. The control sample updates with the draft. Contrast failures report the affected role pair and required ratio. **Save and use** writes the profile and selects it for its mode. If another client saves a newer revision, **Load latest** opens the current source profile. Leaving a changed draft offers **Keep editing** and **Discard changes**. Deleting the selected profile restores the mode's Graphite palette.

## MCP Operations

The local desktop grant publishes `gasset.framework.theme.list`, `gasset.framework.theme.palette`, `gasset.framework.theme.preview`, and `gasset.framework.view.theme_palette`. Grants with application administration also expose `theme.select`, `theme.save`, and `theme.remove`. Use the latest revision from `list` for writes. The editor and MCP share the color validation and persistence path.

## Acceptance

Preview, save, switch, and restart with a custom palette per mode. Change OS theme in Follow System. Review lists, Settings, plugins, window background, selected rows, focus, enlarged text, and narrow windows. Exercise low contrast, stale revision, save failure, delete, and reset. Switch and export a role-based artboard and check geometry, resolved roles, and its 1920 × 1080 PNG.
