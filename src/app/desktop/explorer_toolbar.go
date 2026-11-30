package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type explorerToolbarLayout uint8

const (
	explorerToolbarMinimal explorerToolbarLayout = iota
	explorerToolbarNarrow
	explorerToolbarCompact
	explorerToolbarFull
)

func explorerToolbarLayoutFor(width, fontSize float32) explorerToolbarLayout {
	available := width / max(1, fontSize/13)
	switch {
	case available >= 660:
		return explorerToolbarFull
	case available >= 460:
		return explorerToolbarCompact
	case available >= 176:
		return explorerToolbarNarrow
	default:
		return explorerToolbarMinimal
	}
}

type explorerToolbarState struct {
	layout       explorerToolbarLayout
	search       ui.Handle
	searchButton ui.Handle
	searchOpen   bool
	filterOpen   bool
	filterButton ui.Handle
	focusFilter  bool
}

// The host owns pane commands and their data. Keep one state per pane, and
// enable the window search shortcut only for the active pane.
type explorerToolbarOptions struct {
	Icons             *preferences.IconStore
	Path              func(*ui.Context, explorerToolbarLayout)
	Search            *string
	SearchChanged     func()
	SearchExit        func()
	SearchShortcut    bool
	Back, Forward, Up func()
	Layout            string
	SetLayout         func(string)
	FilterActive      bool
	Filter            func(*ui.Context)
	FilterOpened      func()
	WorkspaceName     string
	PaneMenu          func(*ui.Menu)
	Label             func(string) string
}

var (
	explorerBackIcon    = outlineIcon(`<path d="m15 5-7 7 7 7"/>`)
	explorerForwardIcon = outlineIcon(`<path d="m9 5 7 7-7 7"/>`)
	explorerUpIcon      = outlineIcon(`<path d="m6 13 6-6 6 6M12 7v13"/>`)
	explorerSearchIcon  = outlineIcon(`<circle cx="10" cy="10" r="6"/><path d="m14.5 14.5 5 5"/>`)
	explorerFilterIcon  = outlineIcon(`<path d="M4 5h16l-6 7v5l-4 2v-7z"/>`)
	explorerInfoIcon    = outlineIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 11v5m0-8h.01"/>`)
	explorerPaneIcon    = outlineIcon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M12 5v14"/>`)
	explorerLayouts     = []struct {
		id    string
		label string
		role  string
	}{
		{"Details", "List", "list"},
		{"Grid", "Icons", "grid"},
		{"Tree", "Tree", "tree"},
		{fileColumnsMode, "Columns", "columns"},
	}
)

func explorerToolbar(c *ui.Context, state *explorerToolbarState, paneWidth float32, options explorerToolbarOptions) {
	theme := c.Theme()
	layout := explorerToolbarLayoutFor(paneWidth, theme.FontSize)
	inline := layout >= explorerToolbarCompact
	if inline != (state.layout >= explorerToolbarCompact) {
		searchFocused := state.search.FocusWithin(c)
		state.searchOpen = !inline && searchFocused
		if searchFocused {
			state.search.Focus(c)
		}
	}
	state.layout = layout

	label := options.Label
	if label == nil {
		label = func(name string) string { return explorerToolbarLabel(c, name) }
	}
	if options.SearchShortcut && options.Search != nil {
		bindShortcut(c, "search", func() {
			state.searchOpen = !inline
			state.search.Focus(c)
		})
	}
	openFilter := func() {
		state.filterOpen = !state.filterOpen
		if state.filterOpen && options.FilterOpened != nil {
			options.FilterOpened()
		}
	}
	if options.SearchShortcut && options.Filter != nil {
		bindShortcut(c, "filter", openFilter)
	}

	height := max(28, theme.FontSize+8)
	button := func(key, title, role string, selected bool) ui.Element {
		return explorerToolbarButton(c.Key(key), options.Icons, title, role, height, selected)
	}
	gap := float32(2)
	ui.Row(c.Key("explorer-toolbar")).FillWidth().MinWidth(0).
		Height(height+4).Shrink(0).Padding(0, 4).Gap(gap).AlignItems(ui.Center).
		Role(ui.RoleToolbar).Label(label("Files")).Children(func() {
		if inline {
			shortcutTooltip(c, button("back", label("Back"), "back", false), label("Back"), "back").
				Disabled(options.Back == nil).OnClick(options.Back)
			shortcutTooltip(c, button("forward", label("Forward"), "forward", false), label("Forward"), "forward").
				Disabled(options.Forward == nil).OnClick(options.Forward)
			shortcutTooltip(c, button("up", label("Up"), "up", false), label("Up"), "parent").
				Disabled(options.Up == nil).OnClick(options.Up)
		}
		ui.Row(c.Key("path-search")).Width(0).MinWidth(0).Grow(1).Gap(8).AlignItems(ui.Center).
			Children(func() {
				ui.Row(c.Key("path")).Width(0).MinWidth(0).Grow(1).Height(height).
					AlignItems(ui.Center).Clip().Children(func() {
					if options.Path != nil {
						options.Path(c, layout)
					}
				})
				if options.Search == nil {
					return
				}
				if inline {
					inlineExplorerSearch(c, state, options, layout, height, label)
					return
				}
				toggle := button("search-toggle", label("Search"), "search",
					state.searchOpen || *options.Search != "").Bind(&state.searchButton)
				shortcutTooltip(c, toggle, label("Search"), "search")
				toggle.OnClick(func() {
					state.searchOpen = !state.searchOpen
					if state.searchOpen {
						state.search.Focus(c)
					}
				})
				panel := ui.Popover(c, toggle, &state.searchOpen, func() {
					width := min(float32(240), max(0, paneWidth-16))
					ui.Row(c).Width(width).Gap(4).AlignItems(ui.Center).Children(func() {
						drawApplicationIcon(c, options.Icons, "search", nil, 16)
						// SearchField uses Escape to clear the query. The popover
						// gives Escape to dismissal and keeps the active query.
						input := ui.TextInput(c.Key("popup-query"), options.Search).Search().Height(height).
							MinWidth(0).Grow(1).Label(label("Search files")).Placeholder(label("Search files")).
							Bind(&state.search).OnChange(options.SearchChanged)
						for _, chord := range currentChords(c, "clear_search") {
							if chord.Key != 0 && !chord.Matches(0, ui.KeyEscape) {
								input.OnShortcut(chord.Modifiers(), chord.Key, func() {
									state.searchOpen = false
									state.searchButton.Focus(c)
								})
							}
						}
						button("clear-query", label("Clear search"), "close", false).
							Disabled(*options.Search == "").OnClick(func() {
							*options.Search = ""
							if options.SearchChanged != nil {
								options.SearchChanged()
							}
							state.search.Focus(c)
						})
					})
				})
				if panel.Valid() && panel.Dismissed() && !panel.PressedOutside() {
					state.searchButton.Focus(c)
				}
			})
		filter := button("filter", label("Filter"), "filter",
			options.FilterActive || state.filterOpen).Disabled(options.Filter == nil).Bind(&state.filterButton)
		shortcutTooltip(c, filter, label("Filter"), "filter")
		if options.Filter != nil {
			if state.focusFilter {
				state.filterButton.Focus(c)
				state.focusFilter = false
			}
			filter.OnClick(openFilter)
			panel := ui.Popover(c, filter, &state.filterOpen, func() { options.Filter(c) })
			if panel.Valid() && panel.Dismissed() && !panel.PressedOutside() {
				state.filterButton.Focus(c)
			}
		}
		if layout == explorerToolbarFull {
			for _, mode := range explorerLayouts {
				choice := button(mode.id, label(mode.label), mode.role,
					options.Layout == mode.id).Disabled(options.SetLayout == nil)
				if options.SetLayout != nil {
					choice.OnClick(func() { options.SetLayout(mode.id) })
				}
			}
		} else if layout == explorerToolbarCompact {
			current := explorerLayouts[0]
			for _, mode := range explorerLayouts {
				if options.Layout == mode.id {
					current = mode
					break
				}
			}
			view := button("layout-menu", label("Layout"), current.role, false).
				Disabled(options.SetLayout == nil)
			if options.SetLayout != nil {
				view.PopoverMenuButton(func(menu *ui.Menu) {
					for _, mode := range explorerLayouts {
						if menu.Item(label(mode.label)).Checked(options.Layout == mode.id).Chosen() {
							options.SetLayout(mode.id)
						}
					}
				})
			}
		}
		paneName := label("Pane")
		if options.WorkspaceName != "" {
			paneName += " · " + options.WorkspaceName
		}
		pane := button("pane-menu", paneName, "split", false).
			Disabled(options.PaneMenu == nil)
		if options.PaneMenu != nil {
			pane.PopoverMenuButton(options.PaneMenu)
		}
	})
}

func inlineExplorerSearch(c *ui.Context, state *explorerToolbarState, options explorerToolbarOptions,
	layout explorerToolbarLayout, height float32, label func(string) string) {
	width, placeholder := float32(120), label("Search")
	if layout == explorerToolbarFull {
		width, placeholder = 180, label("Search files")
	}
	clear := func() {
		if *options.Search != "" {
			*options.Search = ""
			if options.SearchChanged != nil {
				options.SearchChanged()
			}
		}
		state.search.Focus(c)
	}
	theme := c.Theme()
	row := ui.Row(c.Key("search-field")).Size(width, height).Shrink(0).Padding(0, 8).Gap(6).
		AlignItems(ui.Center).Radius(4).Background(theme.Surface).Border(1, theme.Border).
		Label(label("Search files")).OnClick(func() { state.search.Focus(c) })
	if row.FocusWithin() {
		row.BorderColor(theme.Focus)
	}
	row.Children(func() {
		drawApplicationIcon(c, options.Icons, "search", nil, 16)
		input := ui.TextInputBase(c.Key("search-query"), options.Search).Grow(1).MinWidth(0).Search().
			Label(label("Search files")).Placeholder(placeholder).Bind(&state.search).
			OnChange(options.SearchChanged)
		if *options.Search != "" {
			bindFocusedShortcut(c, input, "clear_search", clear)
			ui.ButtonBase(c.Key("clear-search")).Size(16, 16).Shrink(0).Label(label("Clear search")).
				KeepFocus().OnClick(clear).Children(func() {
				drawApplicationIcon(c, options.Icons, "close", nil, 16)
			})
		} else {
			bindFocusedShortcut(c, input, "clear_search", options.SearchExit)
		}
	})
}

func explorerToolbarLabel(c *ui.Context, name string) string {
	switch name {
	case "Files":
		return filesLabel(c, "files")
	case "Back":
		return filesLabel(c, "path.back")
	case "Forward":
		return filesLabel(c, "path.forward")
	case "Up":
		return filesLabel(c, "path.up")
	case "Search":
		return filesLabel(c, "search.short")
	case "Search files":
		return filesLabel(c, "search.placeholder")
	case "Clear search":
		return filesLabel(c, "search.clear")
	case "Filter":
		return filesLabel(c, "filter")
	case "Layout":
		return filesLabel(c, "layout")
	case "List":
		return filesLabel(c, "layout.list")
	case "Icons":
		return filesLabel(c, "layout.grid")
	case "Tree":
		return filesLabel(c, "layout.tree")
	case "Columns":
		return filesLabel(c, "layout.columns")
	case "Pane":
		return appLabel(c, "pane.menu")
	default:
		return name
	}
}

func explorerToolbarButton(c *ui.Context, icons *preferences.IconStore, label, role string, size float32, selected bool) ui.Element {
	button := ui.ButtonBase(c).Size(size, size).Shrink(0).Radius(4).Role(ui.RoleButton).
		Label(label).Tooltip(label).Selected(selected)
	theme := c.Theme()
	switch {
	case button.Pressed():
		button.Background(theme.SurfacePressed)
	case button.Hovered():
		button.Background(theme.SurfaceHover)
	case selected:
		button.Background(theme.Selection)
	}
	button.Children(func() { drawApplicationIcon(c, icons, role, nil, 16) })
	return button
}
