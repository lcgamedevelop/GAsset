# Main Window Theme

**Settings → Application preferences → Appearance and colors → Theme** offers Light, Dark, and Follow System. The application publishes the selected appearance through MyGo's theme API. A custom palette controls the application surfaces and viewer chrome. The stored mode is independent of the workspace. [Settings source](../../../src/app/desktop/settings.go) · [Themes and palettes](ui-theme.md)

## Settings to Window

The desktop loads the saved display preferences before opening its window. The current theme and palette are applied when MyGo builds each view. An active artboard with a following palette updates as the appearance changes. The viewer can also select a Light or Dark profile explicitly. [Theme application](../../../src/app/desktop/theme.go) · [Artboard theme](../../../src/app/desktop/artboard_palette.go)

## Acceptance

Verify Light, Dark, and Follow System in the same window and after restart. Check MyGo content and platform window decorations separately. Review the active viewer and a minimized window restored after the theme changes. [Theme artboard](../design/23-theme-states.uipreview)
